# M3b build plan: device certificates (ADR 0023/0024), final

*Kept in the repository 2026-11-26. The operator answered the four questions of §7's "Ask before M3b.1" on 2026-11-26, each with its default: Q24 `--yes` as writer consent on the CLI; Q3 IAM's API host for the reader's token only; X2 the store under the 0700 config root, an ACL check only if M3b.2's spike proves one; Q9 the installer-minted reads as the reader, with resource-scoped grants.*

This plan was judged from two independent plans: Plan A (dependency-first) and Plan B (risk-first). It also draws on four code maps (install-records, credentials, devicekey-federation, cloud-setup). It was checked against:
- `docs/design/adr-0024-design.md` §7 (the scope, :1066-1111);
- D1-D11 (:99-655);
- §9's questions (:1132-1159);
- §11's open items (:1282-1289).

Written 2026-11-24, before M3b's build started. The judge changed no repository file and ran no go command and no test. Beyond the maps, the judge read §7, §9, §11, D2-D7, D10 and D11, and spot-checked these facts:
- `golang.org/x/sys/unix` is already linked on darwin, through `keeper/backup_darwin.go`.
- Its vendored copy defines `SYS_GETATTRLIST` and `ATTR_CMN_EXTENDED_SECURITY`, but has no getattrlist wrapper. `Getxattr` exists.
- `config.Resolve` honours `--config` and `$FARCAST_CONFIG_HOME`.
- `check.sh:397` copies exactly `app instances kinds version world`.

Path shorthand:
- `cli/` is `farsight/cli/internal/cli/`
- `config/` is `farsight/cli/internal/config/`
- `DK/` is `farsight/cli/internal/devicekey/`
- `kube/` is `farsight/cli/internal/kube/`
- `DES` is the design
- `Core/` is `farsight/client/apple/FarSightKit/Sources/FarSightCore/`

M4 (Linux, Windows) is parked. Nothing here is M4-specific. The linux and windows release builds only keep compiling, and the walk's second device is a second config home on the Mac.

---

## 0. The verdict

### The skeleton: Plan A's

The steps run in this order:
1. The foundations, unwired.
2. The consumers, one layer at a time.
3. The documents and `release`'s teardown, before the producer.
4. `install`, the producer.
5. The `device` commands.
6. The fallbacks.
7. The records.

Why this order:
- **No operator-reachable state is ever half-switched.** Until `install` switches (M3b.14), only test fixtures can make a certificate-route record. Every consumer is switched, and tested on such fixtures, before the first real one exists.
- **Pending installs are listed and warned about before they can exist.** `instances` lists them and every command warns at 7 days (M3b.12) before `install` can make the first one (M3b.14). Plan B made pending installs at its .7 and listed them at .10 and warned at .11, so §7's pending bullet and mutation row stood half-delivered for three commits.
- **Everything `install` can make can be released.** `release` prints the teardown (M3b.13) before `install` makes the first certificate-route record, which the cost pillar wants.
- **Each §7 row gets one owner.** Plan A's layering gives each row a natural owner.

### Grafted from Plan B
1. **The paste, line and verify loop, proven early.** `TestSetupPasteThenVerify` runs the real generator under a fake gcloud, feeds the result to the federation fakes, parses the line and verifies (M3b.6). Plan A proved this loop only inside `install`.
2. **An explicit ambient switch in planck and datasphere (`Ambient`).** With neither credential set, the adapters refuse, so "ADC out of the CLI" is enforced in the adapters, not only by a CLI scan (M3b.4).
3. **Adapter-side token sources and the node-account plumbing as their own early step** (M3b.4). It runs in parallel and is reviewed alone.
4. **A goroutine-safe `RoleTokens` with `Invalidate`.** httptransport refreshes in the background (M3b.3).
5. **The pending-to-record hand-off as one config function.** It is `AdoptPending` and `ResumeAdoption` (M3b.2), so its crash windows are tested before `install` uses it.
6. **`Identity.Known` and `Identity.Roles` merged per key,** as `SystemImages` is. A concurrent `device known` or `device renew` then loses no write (M3b.2).
7. **Every record names its routes early.** From M3b.7, M2's `install` writes the writer's route and `reader init` the reader's. The test fixtures move to one helper early. The "no identity means M2's shapes" branch Plan A carried to its M3b.12 is never built, which is no compatibility work. *(2026-12-02, M3b.7: built so: `install` writes the writer as `google_made_key` and the reader as `none`, and `reader init` and `reader record` set the reader to `uploaded_key`. The fixtures did not move to one helper: `setTestRoutes` sits beside the existing root fixtures, which gained routes ([the design's §19](adr-0024-design.md#19-amendments-from-m3b7s-build-2026-12-01-to-2026-12-02)).)*
8. **A fake gcloud written in Go** (the test binary re-executed as `gcloud`, with typed JSON state), not a sh stub. Plan A's stub would have had to model policies, conditional bindings and soft deletes in shell.
9. **Splitting Plan A's large "Google tokens and ADC" step** into planck and registry (M3b.9) and storage, secrets and release (M3b.10).
10. **Review rounds** after M3b.8, M3b.14 and M3b.16, with overlay mutants, as M3a had. *(2026-12-04, M3b.8: the first ran after M3b.8's build: twelve read-only review rounds, each finding verified refute-first, and twelve fix rounds, with overlay mutants run under the network guard ([the design's §20](adr-0024-design.md#20-amendments-from-m3b8s-build-2026-12-02-to-2026-12-04)).)* *(2026-12-06, M3b.9: rounds ran after M3b.9's build too, beyond this list: seven read-only rounds, each finding verified refute-first, and seven fix rounds, with overlay mutants run under the network guard and a final sweep that rebuilt every product mutant ([the design's §22](adr-0024-design.md#22-amendments-from-m3b9s-build-2026-12-05-to-2026-12-06)).)*
11. **The map corrections.** `kube/federated_test.go:754` inverts when the audience narrows. `walkm3achains_test.go:927` keeps passing.
12. **The walk.** It adds a decoy `GOOGLE_APPLICATION_CREDENTIALS`, the baseline user-managed key count of 0, and the second device as a second config home on the Mac.

### Kept from Plan A over Plan B
- **Per-consumer impersonation scopes** (N9). GCS keeps `devstorage.full_control` instead of widening to `cloud-platform` (gcs/client.go:40-43's own reason).
- **Fallback 3 lands with `install`,** so no commit has an `install` with neither `--credentials` nor fallback 3.
- **`release`'s pre-consent gate falls back to after the retype when no reader can read.** Plan B's default refused `release` there, against the cost pillar.
- **A separate `setupblock` package** with an import rule: no os/exec, no net, no file I/O.
- **Dated records appended in every step** (Q5's default; D10's no-moved-line rule), not only at the end.

The gaps neither plan closed are listed in §11.

---

## 1. Rules every step keeps

- **Each step builds and passes `./check.sh` on the dev Mac.** It keeps these compiling and green:
  - the `-tags walk` probe (check.sh:303 vets it);
  - the linux and windows release builds;
  - every test, offline: loopback fakes and a local fake gcloud only.
- **Each step can be committed alone,** but only when the operator asks, and never staging `.claude/`.
- **Any document, kind or vector change moves Swift in the same step.** `CLIReader` requires the commits to be equal (Core/CLI/CLIReader.swift:72-85). All of M3b's Swift changes land in one step, M3b.12.
- **Mutants are applied as `go test -overlay` copies,** never restored with `git checkout`. After each mutant, grep for residue and run the full suite again.
- **gofmt names packages, never the repository root.**
- **Each step's records are written last,** after `./check.sh` passes (§8).
- **Every new seam that would reach the network or a key** joins `refusingdefaults_test.go`.
- **Every new devicekey importer or watched call site** joins `custodyImporters` or `custodyCallers` (DK/custody_scan_test.go:31, :36).
- **The network guard.** At each review round, the new test binaries run under the M3a `sandbox-exec` profile, which refuses every connection but loopback (DES:1302).

---

## 2. At a glance

| # | Sub-milestone | Needs | Gate | Size [inf] |
|---|---|---|---|---|
| M3b.1 | devicekey: the enrolment reopen, `ConsentYes`, staged-certificate read, condition title, provider-list parser, `RemoveRole` guard | — | **Q24** | S, 1 d |
| M3b.2 | config: `Identity` with per-role routes, pending store, `AdoptPending`, path helpers, shape checks; X2 spike | M3b.1 | **X2** (placement) | S-M, 1.5 d |
| M3b.3 | kube: federated `Credential` and mint, pairing by mode, loopback federation, `RoleTokens` with per-consumer scopes, IAM read client, kubetest links and providers fake | — | **Q3** | M-L, 2.5 d |
| M3b.4 | planck and datasphere: neutral token source, `Ambient`, node-account plumbing, `GOOGLE_API_CERTIFICATE_CONFIG` | — | — | S-M, 1.5 d |
| M3b.5 | `setupblock`: every block, the role table, the console guide, the Go fake gcloud | M3b.1 | Q13 shapes it *(2026-12-01, M3b.5: built 2026-11-30 to 2026-12-01 with Q13 still open: the renderer takes the bucket prefix as input, so Q13's answer changes the value it is given, not `setupblock`)* | L, 2.5 d |
| M3b.6 | The three lines, the settle rule, `verifyEnrolment`, paste-to-verify | M3b.3, M3b.5 | — | M, 1.5 d *(2026-12-01, M3b.6: built 2026-12-01, offline and wired into no command, at about 1,000 new product lines and 3,100 new test lines against §5's 400 and 900 ([the design's §18](adr-0024-design.md#18-amendments-from-m3b6s-build-2026-12-01)))* |
| M3b.7 | The cli role opener; every record names its routes; the reader on the certificate route | M3b.1-M3b.3 | N10 *(2026-12-02, M3b.7: taken at its default: opening the reader may renew its leaf on this machine, and `world`'s Usage says so)* | M, 2 d *(2026-12-02, M3b.7: built 2026-12-01 to 2026-12-02, the first step wired into commands, at about 1,660 product lines, 634 of them `identity.go`'s, and about 7,500 new test lines against §5's 600 and 1,300; nothing ran against Google, a cluster or Cloud Shell, and it is not walked ([the design's §19](adr-0024-design.md#19-amendments-from-m3b7s-build-2026-12-01-to-2026-12-02)))* |
| M3b.8 | Consent, then the writer, for cluster writes; `identity_route` plan fact | M3b.7 | **N1** *(2026-12-04, M3b.8: taken at its default: an interactive run of a command whose plan reads the cluster reads that plan as the granted reader before it asks; a reader route whose reader is not granted is refused, naming the reader's remedy, but for `storage key rotate`, which says the pin was not read and asks; and an instance with no reader route, which is what `install` records, shows a summary from the record and this machine's files that says the cluster was not read, asks, and reads as the writer after the yes)* | L, 2 d *(2026-12-04, M3b.8: built 2026-12-02 to 2026-12-04 on M3b.7, at about 3,206 product lines added and 883 removed in 30 files and about 7,900 new test lines in 17 files, against §5's 650 and 1,300, with twelve review rounds and twelve fix rounds; nothing ran against Google, a cluster or Cloud Shell, and it is not walked ([the design's §20](adr-0024-design.md#20-amendments-from-m3b8s-build-2026-12-02-to-2026-12-04)))* |
| M3b.9 | planck and registry through role tokens; registry writes after consent | M3b.4, M3b.8 | N2 *(2026-12-06, M3b.9: settled by the operator on 2026-12-05 at its default, for `toolchain` alone at this step: a terminal question, or `--yes`, and with neither a usage refusal, exit 2; no `--plan` or `--confirm`; its report and its refusal of a tag with that tag's digest need neither. The reconnect's row was settled the same day, at its default)* | M, 1.5 d *(2026-12-06, M3b.9: built 2026-12-05 to 2026-12-06 on M3b.8, at 1,294 product lines added and 619 removed in 21 files and 5,495 new test lines in 8 files, against §5's 550 and 1,100, with seven review rounds and seven fix rounds; nothing ran against Google, a cluster or Cloud Shell, and it is not walked ([the design's §22](adr-0024-design.md#22-amendments-from-m3b9s-build-2026-12-05-to-2026-12-06)))* |
| M3b.10 | storage, secrets and `release` through role tokens | M3b.9 | N2 | M, 1.5 d |
| M3b.11 | D5: recorded number, the reader's resource grants, every installer-minted read as the reader | M3b.10 | **Q9**, N3, N11 | M, 1.5 d |
| M3b.12 | Documents, warnings, kinds, rehearsal, line vectors; Swift lockstep | M3b.3, M3b.6, M3b.7 | N4-N6, N8, N12 | L, 2.5 d |
| M3b.13 | `release`'s teardown block | M3b.5, M3b.10, M3b.11 | — | S, 1 d |
| M3b.14 | `install` from the paste; fallback 3; pending, resume, abandon; the node account required | M3b.6, M3b.12, M3b.13 | **X2** (enforcement), Q16, N14 | L, 2.5 d |
| M3b.15 | `device coordinates`, `ls`, `known`, `rm` | M3b.14 | — | M, 1.5 d |
| M3b.16 | `device add` (with its own abandon) and `device renew` | M3b.15 | Q8, N7, §9.4 | L, 2 d |
| M3b.17 | Fallback 2 for both roles; `reader init`/`record` reworded | M3b.14 | Q16 | M, 1.5 d |
| M3b.18 | Fallback 1 (OIDC, one single-key JWKS per role); separable | M3b.14 | fallback 1 now or later | M, 1.5 d |
| M3b.19 | Records sweep and the M3b walk runbook | all | Q5 | S, 1 d |

**Effort.** The steps add up to about 32 build days, plus about 3 for the three review rounds [inf]. Taken at face value, that is above §7's 3-4 weeks. Plan A read M2's pace as about 40% of its estimates [inf, not re-checked]; at that pace it is about 3 calendar weeks.

The cheapest cuts:
- M3b.18, fallback 1: about 1.5 d. §7's condition for it is met, so cutting it is the operator's call.
- The Swift line parser in M3b.12: about 0.5 d (N8).

---

## 3. Dependency graph

```
M3b.1 devicekey ──┬──► M3b.5 setupblock ──► M3b.6 lines + verifyEnrolment ───────────────┐
M3b.2 config ◄────┤                              ▲                                        │
M3b.3 kube ───────┼──────────────────────────────┘                                        │
                  └──► M3b.7 opener ─► M3b.8 consent ─► M3b.9 planck/registry ─► M3b.10 storage/secret/release ─► M3b.11 D5
M3b.4 planck+datasphere adapters ─────────────────────────┴──────────────────────────────┘
M3b.3 + M3b.6 + M3b.7 ───────────────────────────────► M3b.12 documents + Swift (after M3b.11 in the line)
M3b.5 + M3b.10 + M3b.11 ─────────────────────────────► M3b.13 release teardown
M3b.6 + M3b.12 + M3b.13 (+ X2) ──────────────────────► M3b.14 install ─► M3b.15 device ls/rm/known/coords ─► M3b.16 device add/renew
                                                                     └─► M3b.17 fallback 2 ─► M3b.18 fallback 1 (separable)
all ─► M3b.19 records + runbook ─► the billable walk (approval at G0)
```

- **The critical path** is M3b.3 → M3b.7 → M3b.8 → M3b.9 → M3b.10 → M3b.11 → M3b.13 → M3b.14 → M3b.15 → M3b.16 → M3b.19.
- **Built beside it:**
  - M3b.1, M3b.2 and M3b.4 beside M3b.3;
  - M3b.5 and M3b.6 beside M3b.7 to M3b.11;
  - M3b.12 beside M3b.9 to M3b.11;
  - M3b.17 and M3b.18 beside M3b.15 and M3b.16.
- **The numbering is the commit order.** No step uses anything a later step adds. The pinned refusals in §4 name a later step only as the text an operator would read.

---

## 4. Transitional states, pinned

These states are fixed. Each refusal has a fixed message and a test, and every one ends "nothing was sent". This follows M2's precedent (adr-0023-m2-design.md §0). *(2026-12-02, M3b.7: not all of M3b.7's do. The writer's refusals on the routes M3b.7 does not open, the refusals of the installer's key for Google, which end "the installer's key was not read", and the blank installer key's refusal say nothing of what was sent, since they can be reached after a plan's reads as the reader, the Google ones also after reconnect's read through the tunnel; and those of `reader init` and `reader record` made before they write end "nothing was changed" or "nothing was written". Others M3b.7 made or changed do not end so either, among them `reader grant`'s refusal with no terminal, the record update's refusal of a reader route another command changed while `reader init` or `reader record` ran, the unverified reader's refusal with its route-keyed remedy, and the plan gates' refusal of the reader's state where the writer does not open here.)* *(2026-12-04, M3b.8: fewer still. From M3b.8 none of the installer key's refusals says anything of what was sent, for the writer or for Google: the missing, the unreadable and the unparsable `credentials.yaml` now drop "; nothing was sent", as the blank key's did at M3b.7, since a plan's reader may have read the cluster before the key is loaded. Nor, for either role, do the two record-identity refusals, which also run on a record re-read after writes; nor the writer's refusals of a record with no endpoint, of an unreadable `cluster-ca.crt` and of an endpoint `kube.ParseEndpoint` refuses, from which cli trims kube's tail; nor the writer's identity-store refusals. The reader's keep the tail. M3b.8's new refusals do not end so either: a writer asked for before consent ends "nothing of it was opened", and the interactive reader gates and the new no-terminal texts say nothing of what was sent.)* *(2026-12-06, M3b.9: fewer still. A reconnect now makes no Google call, so no Google refusal follows its read through the tunnel. A role source's refusal drops kube's "; nothing was sent" (`sentNothingUnsaid`), the key-shape refusal among them, since a command may have sent requests before its registry step. M3b.9's new refusals do not end so either: the certificate route's two Google refusals (M3b.9's row) end "the installer's key was not read"; `msgRegistryAnswered` ends "nothing was recorded", followed through a deploy by "; nothing was pushed or deployed"; `msgRegistryRebase` ends "nothing was pushed or deployed"; `toolchain`'s moved registry, `msgToolchainRegistryMoved`, ends "nothing was mirrored"; and its refusal with neither a terminal nor `--yes` says nothing of what was sent.)*

**Two kinds of record.** A certificate-route record exists only in test fixtures until M3b.14. A fallback-route record is what `install` and `reader init` make before M3b.14: the writer on `google_made_key`, the reader on `uploaded_key`. *(2026-12-02, M3b.7: from M3b.7 each names its routes: `install` writes the writer as `google_made_key` and the reader as `none`, `reader init` and `reader record` set the reader to `uploaded_key`, and the rehearsal's record names both fallback routes. Certificate-route records are made by test fixtures alone, `setTestRoutes` among them.)*

| After | Certificate-route record | Fallback-route record |
|---|---|---|
| M3b.1-M3b.6 | nothing reads `Identity` | As at 4bbbb5f. From M3b.4, a blank installer key fails closed in planck and datasphere instead of reaching ADC, and an empty node account keeps the default compute account (until M3b.14). *(2026-11-26, M3b.2: `release`, the commands that open storage (`storage ls`, `cp`, `rm`, `usage` and `key rekey`, and the `secret` commands) and `toolchain`'s registry ensure now refuse a blank installer key when they load it, as `credential_missing`, in words that do not end "nothing was sent". `loadInstallerKey`'s refusal still says "release it", which now names a command that refuses, until M3b.7's message replaces it.)* *(2026-11-27, M3b.3: two fixes of the cluster client's 2LO mint change what a command prints when its cluster client mints from a stored key: a token endpoint's answer Go cannot parse is "no readable answer", and a 3xx whose `Location` does not parse is `credential_refused` named by its status, where it was `cluster_unreachable` ([the design's §14](adr-0024-design.md#14-amendments-from-m3b3s-build-2026-11-27), departure 7).)* *(2026-11-27, after M3b.3: a separate fix the same day changes what a command prints for its cluster API calls: an API server's answer Go cannot parse is "no readable answer"; a 3xx whose `Location` does not parse is `cluster_rejected` named by its status, where it was `cluster_unreachable`; a timeout with no context error, HTTP/2's response-header timeout and net/http's TLS handshake timeout among them, is `timeout`, where it was `cluster_unreachable`; and an exact echo of the bearer in a Status's or a Warning's words reads "(bearer withheld)" ([the design's §15](adr-0024-design.md#15-after-m3b3-the-cluster-apis-errors-2026-11-27)).)* *(2026-11-30, M3b.4: the adapters refuse a blank key, as pinned here, and an empty node account keeps the default compute account. farcast also removes three more variables than planned from its environment, and planck's cluster client refuses a stored key that is not a service-account key ([the design's §16](adr-0024-design.md#16-amendments-from-m3b4s-build-2026-11-30)).)* *(2026-12-01, M3b.5: it changes nothing here: it is wired into no command.)* *(2026-12-01, M3b.6: it changes nothing here: it is wired into no command. Two things change in what farcast is, neither in what a command does: farcast now links devicekey, through `cli/enrolverify.go`, which opens no key; and `clusterKind` maps `kube.ErrIAMRefused`, which no command meets yet, as the cluster API's answers are, row by row: 401 `unauthorized`, 403 `forbidden`, any other status or none `cluster_rejected`, each row after `kube.ErrUnreachable`'s, so an IAM read with no answer stays `cluster_unreachable`; no kind is new ([the design's §18](adr-0024-design.md#18-amendments-from-m3b6s-build-2026-12-01)).)* *(2026-12-06, M3b.9: `toolchain` no longer loads the installer's key itself: the package-level `ensureRegistry` is gone with its "load credentials for" refusal, and `toolchain`'s key is its writer's, told by a stat before it asks, and under `--yes` too (`writerKeyHere`), and refused, after the yes or under `--yes`, when the writer opens, `credential_missing`, in `loadInstallerKey`'s words. `release` and the commands that open storage keep their own loads, until M3b.10.)* |
| M3b.7 | Cluster reads, and plans' cluster reads, run as the federated reader. The writer refuses: "instance %q's writer on the certificate route opens from M3b.8". Google API calls refuse: "… from M3b.9". *(2026-12-02, M3b.7: built so, against the fakes alone. On this route the reader opens from this machine's identity store and reads as the federated reader for `world`, `ps`, `costs`, `usage` and `logs`, and for the plans of kernel deploy, storage deploy, storage key pin, storage key rotate, build and run's deploy plan. The writer's refusal is these words exactly, without "nothing was sent", since `storage key pin --confirm`, `storage key rotate --confirm` and `run --confirm` of the fetch plan make the reader's reads first; `reader grant` also stops there. The Google API refusal is "instance %q's Google API calls on the certificate route are not made before M3b.9; the installer's key was not read", in cli and, word for word, from `storage.Open`, because "from M3b.9" is not true on every path: the registry's and planck's writes come as the writer at M3b.9, storage's, secrets' and `release`'s at M3b.10, and the plans' and storage's reads as the reader at M3b.11 (design D5). `reader init` and `reader record` refuse a reader on this route, and `release` reports one in a line of its own until M3b.13. Such a record is made only by test fixtures until M3b.14 ([the design's §19](adr-0024-design.md#19-amendments-from-m3b7s-build-2026-12-01-to-2026-12-02)).)* *(2026-12-04, M3b.8: the writer's refusal quoted here is gone: on the certificate route the writer opens after the command's consent, `storage key pin --confirm` and `storage key rotate --confirm` go on as the federated writer, and `reader grant` applies its RBAC as it. `run` is refused on such a record before anything is opened, in every run but `--plan`, in the Google API refusal's words, because its deploy plan calls Google (M3b.8's row).)* *(2026-12-06, M3b.9: the Google API refusal quoted here is gone, split in two by what the call is: a plan's Google reads, and the deploy commands' checks before anything is opened, in M3b.11's words, and storage, secrets and `release` in M3b.10's (M3b.9's row). `toolchain` is no longer refused here: it opens the federated writer after its consent.)* | Every record names its routes. A record with no `Identity` is refused by every command: "instance %q's record names no identity route; a farcast before M3b wrote it, and that is not supported". The message names no command that would itself refuse (Plan A's "release it" did). The writer (`credentials.yaml`) and the reader (`reader.key`) open through the one opener. *(2026-12-02, M3b.7: built so. `install` writes the writer as `google_made_key` and the reader as `none`; `reader init` and `reader record` set the reader to `uploaded_key`; the rehearsal names both. The refusal reads "instance %q's record names no identity route; a farcast before M3b.7 wrote it, and that is not supported; nothing was sent": "before M3b.7", since a farcast from M3b.1 to M3b.6 writes such records too. A record whose identity `config.CheckedIdentity` refuses reads `instance %q's record of its identity is refused (%v); nothing was sent`, with config's words naming the field. Both are `credential_missing` and quote the name the operator gave; `instances` lists such a record by its entry's error, `world` refuses it in all five sections and dials nothing, and keeper's scans fail closed on it. The installer's key is read for a Google API call only when the writer is on `google_made_key`, at both layers (cli's `googleAPIRefused` and `storage.Open`), before `credentials.yaml` is read: not on the certificate route alone but on every other writer route, "… not made before M3b.17 …" on `uploaded_key`, "… not made before M3b.18 …" on `public_key`, and "instance %q's record names no writer on this machine, so its Google API calls are not made with the installer's key; the installer's key was not read" on none or with no writer entry, so this machine never acts as a writer its own record says it is not. Of a fallback record's texts, the blank installer key's refusal changed: "instance %q's record names a Google-made key for its writer, and credentials.yaml holds none (a blank key, Application Default Credentials), which farcast does not use", reached only on `google_made_key`, naming no command and claiming nothing of what was sent. Its other texts on a record whose writer is on `google_made_key` and whose reader is on `uploaded_key` or none were left unchanged by M3b.7's third and fourth fix rounds, by two probes of 218 and 185 texts, each comparing its round's texts before and after it, and the existing tests that pin them at M3b.6 pass [unverified beyond those pins] ([the design's §19](adr-0024-design.md#19-amendments-from-m3b7s-build-2026-12-01-to-2026-12-02)).)* *(2026-12-04, M3b.8: the two record refusals quoted here now end without "; nothing was sent", for either role, their words and kind otherwise unchanged: `recordNamed` also runs on a record re-read after writes (storage deploy's after the bucket is minted, rotate's under `--confirm`), where that claim would be false. On a record whose writer is on `google_made_key`, M3b.8 changes the order, the questions, the no-terminal refusals, the plans' facts and digests, and several texts (M3b.8's row).)* |
| M3b.8 | Cluster writes run as the federated writer, after consent. *(2026-12-02, M3b.7: this replaces openRole's refusal "instance %q's writer on the certificate route opens from M3b.8", and the clause " from M3b.8, when the writer on the certificate route opens" that M3b.7's reader-flow remedies append where this machine does not open the writer (`writerStep`); `storage key pin`, `storage key rotate` and `run`'s fetch plan, under `--confirm`, read as the reader and then stop at that refusal; `reader grant`, under `--confirm` or in a terminal, opens the reader, sending nothing, and stops there too; with neither, it refuses before opening anything, with the `writerStep` clause above.)* *(2026-12-04, M3b.8: built so, against the fakes alone, for the commands that call the cluster alone: `kernel meter`, `kernel confirm`, `reader grant`, `git-credential set` and `rm`, `storage key pin`, and `storage key rotate` with a keyholder deployed. The writer opens only after the command's consent (`ConsentConfirmed` after `--confirm`'s comparison, `ConsentAnswered` after a terminal's yes, `ConsentYes` under `--yes`), from this machine's writer keys through `OpenForWrite`, which may renew the writer's leaf in `identity/writer/`; the leaf is exchanged at Google's STS, and the writer's account impersonated. The refusal and the `writerStep` clause quoted above are gone, so on this route the reader flow's remedies read as on `google_made_key`. The commands that also call Google are refused here in `googleAPIRefused`'s words before anything of the writer opens, until M3b.9 to M3b.11: kernel deploy, storage deploy, build, connect's first deploy and resume, and redeploy in every run but `--plan` and `--confirm`, and `run` in every run but `--plan`. A machine whose store holds no writer role is refused `credential_missing` with "'farcast device add %s --role writer' adds it, from M3b.16", as is a record whose writer is on none. Such records are made only by test fixtures until M3b.14 ([the design's §20](adr-0024-design.md#20-amendments-from-m3b8s-build-2026-12-02-to-2026-12-04)).)* *(2026-12-06, M3b.9: they are now refused in `googlePlanRefused`'s words, M3b.11's text (M3b.9's row), in the same runs, until M3b.11. `toolchain`, which also calls Google, now runs here as the federated writer, after its question's yes or under `--yes`.)* | The cluster writer reads `credentials.yaml` only after consent. Only D5's installer-minted Google reads still mint from it before consent, as at 4bbbb5f, until M3b.11. Interactive plans run as N1 says. *(2026-12-02, M3b.7: at M3b.7 the cluster writer reads `credentials.yaml` when it is opened, as at 4bbbb5f, now through the one opener and only for a writer on `google_made_key`; D5's installer-minted Google reads mint from it only for such a writer, and are refused before the file is read on every other writer route.)* *(2026-12-04, M3b.8: built so, with one departure until M3b.9: the cluster writer reads `credentials.yaml` only when it opens, after consent, and before a question `writerReadyHere` only stats it, reading no key; but besides D5's reads a registry the record does not name is ensured before the question, a Google write minted from `credentials.yaml` before consent, by connect and redeploy in a terminal and on the granted paths of kernel deploy and storage deploy. Interactive plans run as N1's default says (M3b.8's section). `kernel meter`, `kernel confirm`, `storage key pin`'s raise and connect's resume now ask, with `--yes` as their consent, and every plan of the 13 commands that is not blocked carries `identity_route`, so their digests changed.)* *(2026-12-06, M3b.9: that departure is ended: no command ensures a registry before its consent, in any mode. A record that names no registry is planned with a registry to be created, said before the question, and the writer creates it, with its pull grant, only after the yes, after `--confirm`'s comparison or under `--yes`. The plan's D5 reads still use the installer's key, where M3b.8 left them: those planck makes through the plan's own role source, until M3b.11, and `storage deploy`'s reads of the bucket's labels and IAM policy through `loadGoogleKey`, until M3b.10.)* |
| M3b.9 | planck and registry writes run as the writer after consent. The installer-minted registry reads in plans refuse: "… as the reader from M3b.11". Storage, secret and `release` refuse: "… from M3b.10". *(2026-12-02, M3b.7: these replace one text M3b.7 gives on every such path, "instance %q's Google API calls on the certificate route are not made before M3b.9; the installer's key was not read", from cli's `googleAPIRefused`, which `loadGoogleKey` (the plans' registry, project-number and IAM reads, the deployer's registry ensure, reconnect's among them, the push grant, the bucket grants), `release`, the package-level `ensureRegistry` (toolchain) and `storageRefused` (every storage and secret command) call before `credentials.yaml` is read, and from `storage.Open`'s `ErrCertificateRoute`, in the same words. Under `--plan` and `--confirm`, kernel deploy, storage deploy, build and run's deploy plan meet it after their cluster reads as the reader.)* *(2026-12-04, M3b.8: `run` no longer meets it there: on such a record `run` is refused in these words before anything is opened or fetched, in every run but `--plan`, `--confirm` of either digest included. Kernel deploy, storage deploy and build still meet it under `--plan` and `--confirm` after their cluster reads as the reader, and connect's first deploy and resume and redeploy at their plans' registry reads; in every other run each is refused in these words before anything is opened.)* *(2026-12-06, M3b.9: built so, against the fakes alone, in these words (departure): "instance %q's Google API reads in a plan on the certificate route are made as the reader from M3b.11; the installer's key was not read" (`googlePlanRefused`), for the plans' D5 reads and the checks at the top of `Run` of connect's first deploy and resume, redeploy, kernel deploy, storage deploy, build and run, whether or not the record names a registry; and "instance %q's Google API calls for storage, secrets and release on the certificate route are not made before M3b.10; the installer's key was not read" (`googleAPIRefused`), for `storageRefused`, the bucket grant's open and `release`, and word for word after "instance %q's " from `storage.Open`'s `ErrCertificateRoute`. Neither says "nothing was sent". So the deploy commands stay refused on this route until M3b.11, plans of records that name no registry included; `toolchain` runs here as the federated writer after its consent, and a reconnect makes no Google call on any route. The M3b.7 note's list no longer holds: `loadGoogleKey` serves only the bucket grant's open, the package-level `ensureRegistry` is gone, and a reconnect has no ensure ([the design's §22](adr-0024-design.md#22-amendments-from-m3b9s-build-2026-12-05-to-2026-12-06)).)* | planck and the registry run through role token sources. The installer-minted registry reads keep the writer route's token, as at 4bbbb5f, until M3b.11. *(2026-12-02, M3b.7: at M3b.7 the installer's key serves those reads only for a writer on `google_made_key`; every other writer route is refused before `credentials.yaml` is read.)* *(2026-12-06, M3b.9: built so on `google_made_key`: every `planck.Open` in cli but `install`'s and `release`'s takes a role's token source (`planck.Config.Tokens`). The plan's D5 reads planck makes, the registry's lookups, the project's number and the repository's IAM policy, use the plan's source, the installer's key read as before; the ensure, its pull grant and the pushes use the writer's, opened after consent. Storage deploy's read of the bucket's labels and IAM policy, and its bucket grant, stay on the installer's key through `loadGoogleKey`, until M3b.10.)* |
| M3b.10 | Storage and secret writes, and all of `release`, run as the writer after consent or the retype. Storage reads refuse: "… as the reader from M3b.11". *(2026-12-02, M3b.7: storage's refusal on this route is a sentinel of its own, `storage.ErrCertificateRoute`, whose words are cli's word for word and which cli kinds `credential_missing`; `storage.Open` reads `credentials.yaml` only for a writer on `google_made_key`, and refuses every other writer route, a record naming no writer and one with no identity with `storage.ErrWriterRoute`, also `credential_missing`. `release` refuses this route before `credentials.yaml` is read.)* | The same, through token sources. Storage reads keep the writer route until M3b.11. |
| M3b.11 | Every D5 read runs as the reader. *(2026-12-02, M3b.7: until then, under `--plan` and `--confirm`, kernel deploy's, storage deploy's, build's and run's deploy plan read the cluster as the federated reader, then refuse their installer-key Google reads (the registry's, the project number's and the IAM policies') in M3b.7's words, having read the cluster; their help texts say so, and that the reader makes those reads from M3b.11.)* *(2026-12-04, M3b.8: but for `run`'s deploy plan, which is no longer computed on such a record: `run` is refused before anything is opened, in every run but `--plan`.)* *(2026-12-06, M3b.9: since M3b.9 those reads are refused in `googlePlanRefused`'s words, "… are made as the reader from M3b.11 …", not M3b.7's, at the plan's role source; storage deploy's plan meets that refusal at its registry step, before its read of the bucket's IAM policy, which goes through `loadGoogleKey`.)* | D5's reads run as the `uploaded_key` reader where it is granted. With no reader route, a read command refuses `credential_missing`. A plan with no recorded number prints the existing `PROJNUM=` line (MS-6). *(2026-12-02, M3b.7: until then D5's reads mint from `credentials.yaml`, as at 4bbbb5f, and only for a writer on `google_made_key`. The cluster reads already refuse a reader on none, `credential_missing`, as before M3b.7: "instance %q has no reader identity; run 'farcast reader init %s'".)* |
| M3b.12 | Documents and warnings carry the identity. | The same. |
| M3b.13 | `release` prints the teardown block. | `release` as at 4bbbb5f, with the reader lines for an `uploaded_key` reader. |
| M3b.14 | `install` makes the first real ones. | `install --google-made-key` records the drawn IDs and the number. M2-shape records are no longer made. |
| M3b.15-M3b.18 | the `device` commands, and fallbacks 2 and 1 | — |

---

## 5. The sub-milestones

### M3b.1: devicekey, the purposes and parsers M3b needs (unwired)

**Goal.** Close M3a's gaps that commands would otherwise work around.

**Changes.**
- `DK/custody.go`:
  - **`(*Store).OpenForEnrolment(r, rnd, now)`.** It is DES:377's "enrolment" purpose. It opens role r's current leaf, renewing it under its own anchor if due, with no consent. Only a resumed `install --coordinates` or `device add` uses it. It is added to the watched list at custody_scan_test.go:46. *(2026-11-26, built: bounded by an enrolment window in the store, and its sites watched per role, as `OpenForEnrolment(Reader)` and `OpenForEnrolment(Writer)` ([the design's §12](adr-0024-design.md#12-amendments-from-m3b1s-build-2026-11-26), departure 1).)*
  - **`ConsentYes`** (Q24's default) and `Consent.Confirmed()`, so M5's broker can admit `--confirm` alone. The kinds stay distinct.
  - **`RemoveRole(Reader)`** refuses while `writer/` exists. That closes the writer-only store pitfall.
- `DK/store.go`:
  - `StagedCertificates(r)`: the staged `anchor.crt` and `leaf.crt`, and whether they are there. It opens no key.
  - `Certificates` also exposes the anchor's `NotAfter`. *(2026-11-26, built as `CurrentCertificates(r)`, a `Certs` with `AnchorNotAfter()`, beside `AnchorWarnsAt` and `AnchorExpiredAt`; `Certificates` keeps its signature.)*
- `DK/ids.go`: a `ConditionTitle` kind. It is `[a-z][a-z0-9]`, 30 characters, and recorded as a D11 trait.
- `DK/google.go`:
  - `CheckProvider` also refuses a present `displayName` or `description` (DES:218), and checks that `name` ends in `/providers/<id>`. *(2026-11-26, built as `CheckNamedProvider(answer, projectNumber, pool, provider, anchorDER, id)`, which compares the whole name; `CheckProvider` stays the walk probe's only.)*
  - New `ParseProviders(listJSON)`, size-bounded, returning `{ID, State, Disabled, RoleID}` and the next page. *(2026-11-26, built as `ParseProviders(listJSON, projectNumber, pool)`, beside `ParseProvider` for one provider; both read strictly, and set `RoleID` only under D3's exact mapping and condition.)*
  - New `RoleIDFromCondition(cond)`. It accepts exactly `AttributeCondition`'s shape, one ID twice, and refuses anything else, two IDs included.

**Delivers.** §7's "D2's custody rules in `devicekey`" (S3b).

**Tests.**
- `OpenForEnrolment(Reader)` never touches `writer/` (mode-000 technique, custody_test.go:223-276).
- The `ConsentYes` kind round trip.
- `RemoveRole` refusal.
- The list parser: paging, `DELETED`, and a two-ID condition refused.
- The custody scan's watched list updated.

**Unwired.** No product importer yet.

**Size.** About 250 product lines and 450 test lines. *(2026-11-26: built at about 900 product lines and 2,300 test lines, with the reviews' fixes.)*

**Risks.**
- `OpenForEnrolment` opens a writer key without consent. The call-site review is its guard, as for `RenewAnchor` and `AddRole`. *(2026-11-26: superseded: an enrolment window in the store's state bounds it, and the scan watches each site by its role.)*
- The list JSON's shape is [inf]; M3a's T4 used `get` only. *(2026-11-26: still [inf]; the parsers fail closed on any other shape.)*

### M3b.2: config, the record, the pending store and the hand-off (unwired)

**Goal.** Every non-secret coordinate has a typed, shape-checked home. The pending store sits outside `instances/`, and the pending-to-record hand-off is one tested function.

**Changes.**
- **New file `config/identity.go`.**
  - `Route`, per role: `certificate`, `public_key` (fallback 1), `uploaded_key` (fallback 2), `google_made_key` (fallback 3), `none`.
  - `Identity{ProjectNumber, Pool, ReaderAccount, WriterAccount, NodeAccount, ConditionTitle, Roles []DeviceRole{Role, Route, Provider, AnchorNotAfter}, Known []KnownProvider{Provider, Role}, EnrolledAt}`.
  - The routes are per role because fallback 3's writer pairs with a fallback 2 reader or none (N13 in Plan A).
  - `CheckedIdentity(meta)` checks each present value against the alphabet it is later rendered into an Owner shell with:
    - the number `^[0-9]{1,20}$`;
    - pool and provider IDs 32 long, SA IDs 30 long, condition titles 30 long, all `[a-z][a-z0-9]*`.
  - It also checks the fields each route requires. The M2-shape fallback routes from M3b.7 carry only the route. M3b.14 tightens fallback 3 to the drawn IDs. *(2026-12-02, M3b.7: built so: `SetRoute(role, route)` writes a role's entry with the route alone, dropping any provider and anchor, and `RouteOf(role)` reads it.)*
  - `ServiceAccountEmail(id, project)`.
  - config keeps its own regexps and does not import devicekey. `config_test.go` imports devicekey to check that every `NewObjectID` and `ConditionTitle` draw passes. *(2026-11-26, M3b.2: `identity_test.go` does.)*
- **`config/instance.go`.**
  - `InstanceMetadata.Identity` (yaml `identity`).
  - `mergeOntoNewer` merges `Identity.Known` and `Identity.Roles` per key, as `SystemImages` is (:648-655).
  - `InstanceCredentials`' doc loses "empty = ADC", and `LoadInstanceCredentials` refuses a blank key.
  - The path helpers: `InstanceIdentityDir`, `PendingDir` and `PendingIdentityDir`.
- **New file `config/pending.go`.**
  - The store: `<config>/pending/<name>/` at 0700, holding `pending.yaml` (0600) and `identity/`.
  - `Pending{Kind (install | device_add), Name, Provider, Project, Region, CostLimit, CreatedAt, State, Draw{Pool, ReaderProvider, WriterProvider, ReaderAccount, WriterAccount, NodeAccount, ConditionTitle}, Route, ProjectNumber}`.
  - States: `keys_made`, `setup_shown`, `coordinates_received`. *(2026-11-26, M3b.1: and one recording that a role's verification passed, written before `EnrolmentVerified`, which M3b.14's resume reads.)* *(2026-11-26, M3b.2: built as `verified`, which the hand-off requires of an entry holding keys or a certificate route ([the design's §13](adr-0024-design.md#13-amendments-from-m3b2s-build-2026-11-26), departure 1).)*
  - Functions: `CreatePending` (exclusive `Mkdir`), `Save`/`LoadPending` (atomic; through `readFile`, so `ObserveReads` sees it), `ListPending`, `PendingExists` and `RemovePending` (refuses a symlink). Names are validated before any path is built.
  - **`AdoptPending(name, meta)`** hands off in pitfall 10.1's order:
    1. `CreateInstance`;
    2. `SaveInstanceMetadata`, with `Identity` and status `provisioning`; *(2026-11-26, M3b.2: `running` for a device add's entry, whose instance is there already (M3b.16).)*
    3. rename `identity/` into the instance;
    4. `RemovePending`.

    It refuses an existing destination `identity/`.
  - **`ResumeAdoption(name)`** finishes a hand-off when both the record and the pending entry exist.
- **X2 spike** (no shipped code). It answers whether a cgo-free raw `getattrlist(ATTR_CMN_EXTENDED_SECURITY)` through the already-linked x/sys/unix reports an inherited ACL on the dev Mac. That is [unverified]: x/sys has no wrapper, and Apple does not support raw syscalls. The result feeds X2's enforcement decision before M3b.14. *(2026-11-26, M3b.2: run as scratch code, twice: yes on the dev Mac, with costs ([the design's §13](adr-0024-design.md#13-amendments-from-m3b2s-build-2026-11-26)).)*

**Tests.**
- Round trip; the per-key merge under two concurrent writers.
- Every shape refused with hostile values: a control character, `/`, `..`, uppercase, a wrong length.
- `ListInstances` never lists a pending entry.
- Exclusive create.
- `AdoptPending` failing at each of its steps, then `ResumeAdoption`.
- The abandon precondition `PendingOnly(name)` refuses when a record exists.
- `ObserveReads` sees `pending.yaml`.

**Unwired** until M3b.7, where the opener reads the record, and M3b.14, where `install` writes it. *(2026-12-02, M3b.7: wired from M3b.7: the opener reads the record's routes; every command that loads a record refuses one that names none, or whose identity `CheckedIdentity` refuses (`checkRecordIdentity`); and `install`, `reader init`, `reader record` and the rehearsal write the routes alone. The certificate route's record is written from M3b.14, and the pending store and `AdoptPending` stay unwired until then.)*

**Size.** About 450 product lines and 700 test lines. *(2026-11-26, M3b.2: about 1,550 and 3,200.)*

**Risks.** The field set is fixed before its consumers exist, so expect a dated design amendment. *(2026-11-26, M3b.2: the design's §13 records what the build changed.)*

### M3b.3: kube, the federated credential, role tokens and IAM's read host (unwired; Q3)

**Goal.**
- A `kube.Client`, and a per-role token source, minted from a device leaf through STS and IAM Credentials.
- The reader can read providers at IAM's API host, and no other identity can. *(2026-11-26, M3b.1: the list reader requires status 200, caps the pages it follows and refuses a page token it was already given; `ParseProviders` leaves those to it.)* *(2026-11-27, M3b.3: built: `NewIAMReader` takes the reader's federated credential alone and refuses a key and the writer's before anything is sent. Only a 200 is read, at most 1 MiB; a list makes at most 50 requests and refuses a page token it was already given ([the design's §14](adr-0024-design.md#14-amendments-from-m3b3s-build-2026-11-27), departure 1).)*
- All of it testable from package cli.

**Changes.**
- **`kube/credential.go`.** A federated variant, held two pointers deep and built only by `NewFederatedCredential(fed, audience, ClientIdentity, email, role)`. The audience comes only from `Audience`. *(2026-11-27, M3b.3: built so. Before anything is sent it refuses a nil Federation, an audience Exchange's guard refuses (any but `Audience`'s number form), an unusable `ClientIdentity`, an email not in `GenerateAccessTokenPath`'s shape and a role other than reader or writer, naming the part and never its value.)*
- **`kube/token.go`.**
  - `newClient` (:48-76) gets a federated mint: *(2026-11-27, M3b.3: built. The federated token is reused until it is within 225 s of its expiry, the margin a service account's token has, and a failed exchange caches nothing. For a federated credential no token client is built.)*
    - exchange, caching the federated token per credential until `ExpiresIn` minus a margin (D5.1: one exchange per role per process);
    - then `Impersonate`;
    - an IAM 401 re-exchanges once.
  - `tokenCache` is unchanged, so a cluster 401 re-impersonates without re-exchanging.
  - `pair()` (:220-241):
    - the origin comes from the `Federation`'s mode (Google or loopback), never from the email's domain;
    - a loopback federation pairs only with a loopback endpoint;
    - `Config.Identity` must equal the credential's role;
    - `TokenURI` and `UniverseDomain` must be empty. *(2026-11-27, M3b.3: so must the private key and its ID, and `Email` must be the account the credential impersonates, so an edited copy is refused ([the design's §14](adr-0024-design.md#14-amendments-from-m3b3s-build-2026-11-27), departure 4).)*

    This resolves the `.invalid` and `GenerateAccessTokenPath` clash. Loopback credentials keep `*.iam.gserviceaccount.com` emails.
- **`kube/federated.go`.**
  - `checkAudience` narrowed to the number form. This inverts `federated_test.go:754`. `walkm3achains_test.go:927` keeps passing, and the walk-tagged I5 path now refuses locally (a dated amendment). *(2026-11-27, M3b.3: done: `TestAudienceShapes` is inverted, `TestWalkM3aAudienceForProjectID` passes, and the design's I5 carries the note.)*
  - `Federation` gains a mode.
  - Exported `NewLoopbackFederation(sts, iamCredentials, iamAPI, roots)` admits only `127.0.0.1` and `::1` literals. A source scan checks that only `_test` files and `internal/rehearsal` call it. *(2026-11-27, M3b.3: built, and the test-only `NewFederationForTest` is gone. Each address is the IPv4 or the IPv6 loopback literal with a port written canonically, nil roots are refused, and each host's dialer reaches its own address alone. The scan is `TestOnlyTheRehearsalCallsNewLoopbackFederation`.)*
  - `TestProductExchangesCarryNoKnobs`: no product caller passes a subject chain or scopes (DES:1259). *(2026-11-27, M3b.3: built. After the security review it also flags a function value, an alias and any declaration of an identifier named `nil`, and a planted module checks the scans' walk (`TestSourceScansWalkTheModule`).)*
- **`kube/tokensource.go`** (new).
  - `RoleTokens` with `Token(ctx) (string, time.Time, error)`, the signature planck's and datasphere's neutral interfaces take, and `Invalidate(token)`.
  - It is goroutine-safe, because httptransport refreshes in the background (transport.go:90).
  - It holds one federated token per role per process, and one impersonation per consumer. *(2026-11-27, M3b.3: built as one federated token per credential, which every copy of it and every consumer of it shares; one per role per process once M3b.7's opener builds one credential per role, since a second credential for the same role exchanges on its own ([the design's §14](adr-0024-design.md#14-amendments-from-m3b3s-build-2026-11-27)).)* *(2026-12-02, M3b.7: built so for the certificate route: `openRole` keeps one credential per role per identity store per process (`roleCredentials`, D5.1), under one mutex, its refusals not cached; the key routes still build one per client, as before M3b.7.)*
  - **N9: each consumer has its scopes from a closed list:**
    - `ScopesCluster` = `TokenScopes`, exactly D5.2's;
    - `ScopesStorage` = `devstorage.full_control`;
    - `ScopesRegistry` = `cloud-platform`.

    `ImpersonationBody` takes one of them; the pinned body and the IAM fake follow. This is a dated amendment to D5.2 for the non-cluster consumers. *(2026-11-27, M3b.3: built, with a fourth set, unexported, for the reader's IAM read: `TokenScopes`, the pair M3a's T4 read the providers with. `TokenSourceFor` refuses it. D5.2 carries the note ([the design's §14](adr-0024-design.md#14-amendments-from-m3b3s-build-2026-11-27), departure 2).)*
  - `TokenSourceFor` wraps a 2LO credential (`reader.key`, `credentials.yaml`) with the same per-consumer scopes, so every route yields a token source. *(2026-11-27, M3b.3: built. The key route fixes the token URL to `GoogleTokenURL`, logs nothing, and takes only `GenerateAccessTokenPath`'s email shape ([the design's §14](adr-0024-design.md#14-amendments-from-m3b3s-build-2026-11-27), departure 5).)*
- **`kube/iamread.go`** (new).
  - `IAMHost = "iam.googleapis.com"`.
  - `IAMReader` accepts only a federated reader's `RoleTokens`. *(2026-11-27, M3b.3: built as `NewIAMReader(cred)`, which takes the reader's federated credential alone and makes its own token source; refusing a key or the writer's credential is `ErrEndpointRefused`, and IAM's refusals of a read wrap a new sentinel, `ErrIAMRefused` ([the design's §14](adr-0024-design.md#14-amendments-from-m3b3s-build-2026-11-27), departures 1 and 3).)*
  - Its client: `Proxy` nil, system roots, TLS 1.2 or later (Q4), no client certificate, no redirects, a size cap, body-free errors typed by step, the bearer only to `IAMHost`, `User-Agent` `kube.UserAgent` (Q14).
  - `GetProvider` and `ListProviders` (paging) take paths built only from shape-checked parts.
- **kubetest.**
  - A `Server` option `WithFederation(f)`: the cluster fake authenticates the IAM fake's SA tokens with id and email. Its own `/token` check stays. *(2026-11-27, M3b.3: with `WithFederatedIdentity(id, email)` beside it. Only a token carrying exactly the cluster scope list is accepted; a storage- or registry-scoped one gets 401.)*
  - The providers keep their PEM, mapping, condition, state and `disabled`. *(2026-11-27, M3b.3: and `expireTime`. `AddProvider` keeps its signature and now panics on a role ID that is not 32 lowercase hex characters.)*
  - New `RemoveProvider` (to `DELETED`), `DisableProvider`, `Unbind` and `GrantPoolViewer`. *(2026-11-27, M3b.3: and `RevokeFederatedTokens`. The IAM Credentials fake lists the tokens it issued, never their values (`ServiceAccountTokens()`), and `WithServiceAccountTokenLifetime` sets their lifetime.)*
  - An IAM API listener serving get and list, with the bearer checked. *(2026-11-27, M3b.3: with `WithIAMAPIAnswer(code, body)`. The path and the method are checked before the bearer, and it answers 400 to some inputs Google is not known to refuse [inf].)*
  - An exported non-testing `Start` for the rehearsal. *(2026-11-27, M3b.3: built as `StartFederation`, which `NewFederation(t, …)` wraps ([the design's §14](adr-0024-design.md#14-amendments-from-m3b3s-build-2026-11-27), departure 8).)*

**Owns rows.**
- R1: a bearer only to IAM Credentials, and the reader's to IAM's API host only; a writer token there fails.
- R2: the client certificate only to STS, through `newClient` and both new clients.
- R3: the environment proxy.
- R4: a URL from input or a file, the loopback constructor given a non-loopback host included.
- R10: a body in an error, in the mint and the IAM client.

**Tests.**
- New:
  - `TestFederatedClientReadsTheCluster`: the username is the SA's email.
  - `TestOneExchangePerRolePerProcess`, counted by `Federation.Requests`.
  - `TestClusterUnauthorizedReimpersonatesOnly`.
  - `TestIAMUnauthorizedReexchangesOnce`.
  - `TestFederatedPairingRefusesEachMismatch`.
  - `TestRoleTokensConcurrentRefresh`, under `-race`.
  - `TestPerConsumerScopes`.
  - `TestIAMReaderRefusesAWriter`.
  - `TestListProvidersPagesAndDeleted`. *(2026-11-27, M3b.3: where package `kube` holds a name above, its wire half in package `kube_test` carries a suffix: `TestIAMReaderRefusesAWriterAtTheFake`, `TestListProvidersPagesAndDeletedOnTheWire` and `TestPerConsumerScopesAtTheCluster` ([the design's §14](adr-0024-design.md#14-amendments-from-m3b3s-build-2026-11-27), departure 9).)*
- Extended:
  - `TestFederatedFixedValues`;
  - `TestNewFederationURLsAreTheConstants`, now with `IAMHost`;
  - `TestFederationTransportsHaveNoProxy`;
  - `TestIdentityTransportSendsOnlyToItsHost`;
  - `TestBearerOnlyToIAMCredentialsHost`;
  - `TestFederationTypesNeverFormat`;
  - `TestFederatedHasNoInitTimeState`.

**Unwired.** No cli caller. *(2026-11-27, M3b.3: no cli product file calls it. Two fixes of code that predates it, in the cluster client's 2LO mint, reach every cluster call ([the design's §14](adr-0024-design.md#14-amendments-from-m3b3s-build-2026-11-27), departure 7).)*

**Size.** About 800 product lines and 1,500 test lines. *(2026-11-27, M3b.3: about 1,970 and 4,800.)*

**Risks.**
- The pairing change must keep `TestAuthorizationOnlyToTheEndpointHost` intact. *(2026-11-27, M3b.3: it did: that test is unchanged and passes.)*
- The scope change moves a pinned body. *(2026-11-27, M3b.3: it moved with `ImpersonationBody`'s scopes; `TestImpersonationBodyIsExact` pins the body of each set.)*
- The walk-tagged probe must still compile. *(2026-11-27, M3b.3: it compiles, and is vetted and linted with the `walk` tag.)*

### M3b.4: planck and datasphere, token sources, `Ambient` and the node-account plumbing (adapters)

**Goal.**
- The adapters take a neutral token source.
- Neither adapter reaches ADC unless told to explicitly.
- planck can name a dedicated node account.

**Changes.**
- **`planck/types.go`.**
  - `Config.Tokens`: a neutral interface `Token(ctx) (string, time.Time, error)`, so planck does not import auth.
  - `Config.Ambient bool`.
  - Setting both credentials is refused, and so is neither without `Ambient`. `String()` redacts both. *(2026-11-30, M3b.4: built, refusing also `Ambient` beside a credential, a blank key and a typed-nil source; `New` calls `Check` too ([the design's §16](adr-0024-design.md#16-amendments-from-m3b4s-build-2026-11-30), departure 1).)*
- **gke.**
  - `newClient` (client.go:87-101) wraps the token source with `auth.NewCredentials{TokenProvider}` and passes `option.WithAuthCredentials`. *(2026-11-27, M3b.3: `RoleTokens` never returns a zero expiry, which the vendored cache would take as fresh forever, and is goroutine-safe; a small adapter from its `Token(ctx)` to the vendored `auth.TokenProvider` is needed ([the design's §14](adr-0024-design.md#14-amendments-from-m3b3s-build-2026-11-27)).)* *(2026-11-30, M3b.4: built, as `tokenProvider` and `tokenCredentials` in gke and gcs; the cluster client also refuses a token source while `GOOGLE_API_GO_EXPERIMENTAL_DISABLE_NEW_AUTH_LIB` reads true, and a key that is not a service-account key ([the design's §16](adr-0024-design.md#16-amendments-from-m3b4s-build-2026-11-30), departures 2 and 4).)*
  - `registryCredentials` (registry.go:594-600) feeds `httptransport.Options{Credentials}` and `RegistryToken`.
  - `DetectDefault` runs only under `Ambient`.
- **datasphere.**
  - `types.go` mirrors both fields; mirrored, not imported.
  - `gcs/client.go` `storageCredentials` likewise.
  - `datasphere/cmd/datasphere/main.go` sets `Ambient` when it has no `--credentials`.
- **The planck harness.** `Ambient` when it has no `--credentials`, and a new `--node-service-account`.
- **Both `hardenEnvironment`s** (cli.go:68-78, planck/cmd/planck/main.go:47-57) unset `GOOGLE_API_CERTIFICATE_CONFIG`. *(2026-11-30, M3b.4: built, with `GOOGLE_API_GO_EXPERIMENTAL_DISABLE_NEW_AUTH_LIB`, `EXPERIMENTAL_GOOGLE_API_USE_S2A` and `GOOGLE_CLOUD_QUOTA_PROJECT` unset too, from the review ([the design's §16](adr-0024-design.md#16-amendments-from-m3b4s-build-2026-11-30), departure 2).)*
- **The node account.**
  - `ClusterSpec.NodeServiceAccount`, carried in `createInput`.
  - `planCreate` shape-checks a non-empty value: local part 6-30, domain `<project>.iam.gserviceaccount.com`. An empty value keeps the default compute account, pinned until M3b.14.
  - `buildCluster` sets `Autoscaling.AutoprovisioningNodePoolDefaults.ServiceAccount`, and leaves `OauthScopes` unset [unverified]. *(2026-11-30, M3b.4: built; still [unverified] until the walk.)*
  - `get()` reads the account back, and `waitReady` refuses a RUNNING cluster whose account differs from the one asked for. That covers adopted clusters. *(2026-11-30, M3b.4: built; the refusal words what it read and never quotes it.)*
  - `RegistrySpec.NodeServiceAccount`: when it is given, `grantPull` binds it with no `projects.get`. *(2026-11-30, M3b.4: built.)*
  - The integration test passes a node account.
- **CLI scan `TestCLINeverSetsAmbient`.** No CLI file sets `Ambient`. So the CLI's blank-key paths (release.go:112, storage/storage.go:88, fatline.go:552) now fail closed in the adapters. *(2026-11-30, M3b.4: built, over every shipped file of the module, not only the CLI's, with its detector and path rule tested ([the design's §16](adr-0024-design.md#16-amendments-from-m3b4s-build-2026-11-30), departure 5).)*

**Owns.**
- R15: `TestBuildClusterNamesTheNodeAccount`. A mutant that drops the field fails.
- §7's ADC bullet (S11).
- The token-provider clause of D6's wiring (S8b).
- The "`buildCluster` names it, and a test checks the request" clause of the node account (S7a).

**Tests.**
- `TestConfigRefusesBothCredentials` and `TestConfigRefusesNeitherWithoutAmbient`.
- A fake token source drives the cluster, registry and GCS clients, a background refresh included.
- The `waitReady` mismatch refusal.
- `harden_test.go`.

**Size.** About 400 product lines and 700 test lines. *(2026-11-30, M3b.4: about 610 and 1,810.)*

**Risks.**
- Autopilot honouring the account is [inf].
- httptransport replaces the token provider in place.
- A CLI test that relied on a blank key.

### M3b.5: the `setupblock` package, the role table, the console guide and a fake gcloud (unwired)

**Goal.** Every Cloud Shell block and the console guide, produced deterministically from recorded values only, tested offline.

**Changes.**
- **A new package, `farsight/cli/internal/setupblock`.**
  - Its import rule test allows the standard library and devicekey (go-yaml in tests): no os/exec, no net, no file I/O. *(2026-12-01, M3b.5: built stricter, as `TestImportRule`: it also refuses `time`, `crypto/rand`, `math/rand`, `log`, `log/slog` and `embed`, and any printing, and only `input.go` imports devicekey ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departure 20).)*
  - It is listed in `custodyImporters`. It renders public bytes and opens no key. *(2026-12-01, M3b.5: as its one importing file, `setupblock/input.go`: the list names files, not packages.)*
- **Inputs:**
  - `Instance{Project, Pool, ReaderAccount, WriterAccount, NodeAccount, ConditionTitle, BucketPrefix}`;
  - `Device{Roles []Anchor{Role, Provider, RoleID, AnchorDER}}`. *(2026-12-01, M3b.5: built so, with no instance name and the accounts as IDs, not emails. Beyond these two, `DeviceRm` takes `Provider{ID, RoleID}` values, `Release` a list of provider IDs and `AddWriterRole` one `Anchor`. Each renderer requires only the fields it needs and refuses any it is given outside its shape, and a refusal wraps `ErrInput`, names the field and never quotes the value ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departure 5).)*
- **Renderers**, each returning `Block{Text, SHA256}` with the full hex digest (ADR 0023:219):
  - `Setup`;
  - the shared `InstancePart`: APIs, number, counts, SAs and grants, used by every route;
  - `AddDevice`, `AddWriterRole`; *(2026-12-01, M3b.5: each reads the project's number, stops, having changed nothing, where the list of enabled APIs is read and lacks the IAM API, and reads the pool with three answers (`requirePool`): absent or DELETED stops it, and any other failed read is refused and stops it, never called absent ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departures 15 and 16).)*
  - `Renew`: update-x509, one anchor per provider; *(2026-12-01, M3b.5: it reads no number; it first reads the enabled APIs and stops, having changed nothing, where the IAM API is not among them. Its refusals name a limit, or a validity or lifetime, as M3a's did ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departures 15 and 18).)*
  - `DeviceRm`; *(2026-12-01, M3b.5: from `Provider{ID, RoleID}` values: it removes every binding of their principals on the reader's and the writer's accounts, whatever the role (`--all`), then deletes the providers ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departures 5 and 8).)*
  - `Abandon`: reads NUMBER itself, and deletes the pool only if no other non-`DELETED` provider is in it; *(2026-12-01, M3b.5: built so, and only once the pool's providers were listed. It also takes an empty `Pool` with an empty `Device`, a pending install on a route with no pool, and deletes the accounts only when nothing above was incomplete ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departures 6 and 13).)*
  - `AbandonDeviceAdd`: this device's providers and bindings only (§11, gap 7); *(2026-12-01, M3b.5: built; it also takes a writer alone, for an unfinished `AddWriterRole`.)*
  - `Release`: route-aware, the node SA last; *(2026-12-01, M3b.5: with an empty `Pool` it renders no pool lines. With one, it removes every binding of the pool's principals on the three accounts, then the grants; deletes the providers the record names, then every provider still listed that is not DELETED, then the pool; and deletes the accounts only when nothing above was incomplete ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departures 6, 7 and 13).)*
  - `GoogleMadeKey`, fallback 3: `InstancePart`, then console steps that make the writer's key and download it to the Mac. The block never makes a key, so no secret sits in Cloud Shell's home; *(2026-12-01, M3b.5: built; after its done line, and only when nothing was refused, the block prints the setup line with no pool and no provider, then the console steps itself, since console prose after the end tag would run as shell ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departures 3 and 4).)*
  - `ConsoleGuide` (Q7: beside the block). *(2026-12-01, M3b.5: it returns `Guide{Steps, Block}`, structured steps of public values for the FarSight wizard later, with the `Block` rendered from them, and covers Setup's route only. Its principals carry `ProjectNumberPlaceholder` for the number, its last step asks for the project's number, not the setup line, and it tells the human to leave every display name empty ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departures 1 and 2).)*

  Fallbacks 2 and 1 come in M3b.17 and M3b.18.
- **One Go role table,** the single source for the block, the guide and the tests:
  - writer, project: `container.admin` and `artifactregistry.admin`, with `--condition=None`;
  - writer: conditional `storage.admin`, with the random title, no description, and a prefix built from `datasphere.BucketNamePrefix`; *(2026-12-01, M3b.5: under phase 3's walked expression. Whether that admits storage resources that are neither a bucket nor an object, such as managed folders, in every bucket of the project is [inf], left for M3b's walk.)*
  - writer: `iam.serviceAccountUser` on `NODE_SA` only;
  - reader, project: `container.clusterViewer` and `iam.workloadIdentityPoolViewer`;
  - node, project: `container.defaultNodeServiceAccount`.
- **The shell** (D7:428): *(2026-12-01, M3b.5: built so. A teardown's read gives three answers: found; absent, a state read exactly DELETED or gcloud's `NOT_FOUND` line at the start of a line of its error [inf: that line's form]; and not read, which keeps the object and marks the block incomplete. A read is never retried. Every create block ends with the INCOMPLETE check, and a teardown tries every line, then exits 1 if anything was refused or not read ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departures 11 and 12).)*
  - `sh -s` with neutral here-document tags and `set -eu`;
  - a y/N on the project from `</dev/tty`;
  - every gcloud line `--quiet </dev/null`;
  - `retry` and `retry_slow`; *(2026-12-01, M3b.5: `retry` makes 5 tries, waiting 5, 10, 15 and 20 s; `retry_slow`, for a grant or binding naming an account the block may have just created, makes 7, waiting 10 to 60 s.)*
  - trust stores from `devicekey.TrustStoreYAML` into `mktemp` files under their own neutral tags;
  - the condition through a here-document file and `--condition-from-file`. `m3aQuote`'s alphabet cannot carry `"()!|`.
- **The setup block,** in order:
  1. enable the APIs; *(2026-12-01, M3b.5: seven: D7's four, Kubernetes Engine and Artifact Registry (phase 1), and Cloud Storage, the IAM API first. Setup has no stop for the IAM API, nor have `InstancePart` and `GoogleMadeKey`: each enables it before its first iam call ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departure 10).)*
  2. read NUMBER;
  3. print the two Workload Identity counts, counts only. They use gcloud `--flatten`/`--format` with grep and awk, and cache each role's describe. A custom role the Owner cannot read counts as unknown and asks. A count other than 0 asks y/N, and a no stops before any create; *(2026-12-01, M3b.5: the y/N is also asked when the project's or an account's policy cannot be read. The second count takes a role as acting as an account if it holds `getAccessToken`, `actAs`, `serviceAccountKeys.create`, `signJwt` or `signBlob` (the last two [inf]), wider than D4's two ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departures 9 and 14).)*
  4. create the pool if absent; a `DELETED` pool stops with a clear line;
  5. one provider per role; *(2026-12-01, M3b.5: a DELETED provider of the same ID stops the block too.)*
  6. the three SAs, with no display name;
  7. the grants, marking the block INCOMPLETE on a refusal;
  8. the bindings;
  9. `complete()` prints the setup line only if nothing was refused. *(2026-12-01, M3b.5: the tag `s1`, then the project's ID, its number, the pool's ID, the reader's and the writer's provider IDs (`-` on a reader-only setup) and the three account IDs: nine fields (`SetupLineTag`, `AbsentField`). It is the only line a block prints for the installer. `InstancePart` and `GoogleMadeKey`, which have no pool, print it too, with `-` for the pool and both providers. M3b.6 owns its parser ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departure 4).)*

  A refusal names the policy that refused (fallback 4). *(2026-12-01, M3b.5: built; it prints policy names and fixed words only, never Google's message.)*
- **Ported from `walkm3ablocks_test.go`:** `m3aRetry`, `hereDoc`, `providerExists`, `createX509`, `createSA`, `grantProject`, `bind`, `unbind`, `ungrantProject`, `poolPresent`, `deleteProvider`, `deletePool`, `deleteSA` and `updateTrust`. The probe file stays as walked. *(2026-12-01, M3b.5: ported under new names: `m3aRetry` as `retryFuncs`, `grantProject` and `ungrantProject` as `addGrant` and `removeGrant`, and M3a's `m3aScript`, `m3aQuote` and `yn` as `script`, `quote` and `refused`. `requirePool` and `iamEnabled` are new, not ports. M3a's API record in `$HOME` and its `disableAPIs` are not ported: no block writes outside `mktemp`, and none disables an API ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departure 19).)*
- **The fake gcloud,** in a test-support package `setupblock/gcloudtest`. A scan checks that only `_test` files import it. *(2026-12-01, M3b.5: built; execgate's `fakeTrees` also lists it, so `./check.sh` step 1b refuses it in farcast, as it does kubetest.)*
  - It is the test binary re-executed as `gcloud` through a wrapper on `PATH` in `t.TempDir()`, with its state in a JSON file. *(2026-12-01, M3b.5: built so, with a `mktemp` wrapper on `PATH` too, since macOS's ignores `TMPDIR`. It accepts only the invocations the blocks make and fails the test on any other; every prefix is taken from snapshots of the project, not by interrupting the shell; and a block that prints a line of the fake's standard error fails its test ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departure 21).)*
  - It models: *(2026-12-01, M3b.5: also IAM refusing a missing account and a principal with another project's number, Google rewriting a deleted account's members to their `deleted:` form [inf], and, with `IAMNeedsItsAPI`, Google refusing the project's iam calls while the IAM API is not enabled [inf] ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departures 15 and 21).)*
    - the project number and the APIs;
    - pools and providers, `ACTIVE` or `DELETED`, with 30-day ID reservation;
    - SAs;
    - project and SA policies with conditional bindings;
    - `roles describe` for basic and custom roles; *(2026-12-01, M3b.5: and predefined roles, and custom roles in a project or an organization, any of them possibly unreadable. A describe that names nothing of the project's is not refused while its IAM API is off [inf] ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departure 21).)*
    - describe of a soft-deleted object, both as `DELETED` and as `NOT_FOUND`;
    - refusal injection per verb.
  - `/dev/tty` is substituted in the harness copy only. A separate test pins the product text to `/dev/tty`.
  - No exec-allowlist line: test-only exec is outside the shipped binaries.

**Owns rows.**
- R12: two anchors in one provider, or two IDs in one condition.
- R13: the trust-store YAML, with one anchor whose `pemCertificate` is the DER byte for byte.
- R14: each member form, basic and custom roles, bindings on an SA or the project, and a no that stops before any create. *(2026-12-01, M3b.5: tested by `TestCountsCountWhatD4Counts` and `TestCountsReadWhatD4Counts`. A policy that cannot be read asks too, and the second count is wider than D4's words ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departures 9 and 14).)*
- R16: `Abandon`'s, `Release`'s and `DeviceRm`'s blocks against every prefix of the setup, then every prefix of themselves, with `DELETED` left. *(2026-12-01, M3b.5: tested by `TestTeardownsCompleteAfterEveryPrefix` in both describe modes, `AbandonDeviceAdd` included. Once its question is answered y, a teardown has four endings: complete, not complete, the project number's stop and the IAM API's stop. At the setup's zero prefix, where the IAM API was never enabled, it ends on its IAM stop line, exit 1 with nothing changed, and completes only once that API is enabled ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departure 15).)*
- R20: `farcast` outside the condition prefix, or the instance's name.

**Delivers.** §7's generator bullet, the console guide included (S6), and "each role its own provider" (S3a).

**Tests.** *(2026-12-01, M3b.5: 69 top-level tests. Beyond those below, the blocks run under the fake: Setup end to end and resumed after every prefix, Setup and the teardowns under refusals, and the teardowns and the change blocks with the IAM API off and with the API list unread.)*
- The writer allowlist:
  - `workloadIdentityPoolAdmin`, `serviceAccountAdmin`, `projectIamAdmin` and `serviceAccountTokenCreator` never appear;
  - `iam.serviceAccountUser` never appears in a `projects add-iam-policy-binding`, and appears exactly once, on `$NODE_SA`, for `$WRITER_SA`.
- M3a's ten offline block tests, ported.
- `BlocksAreReproducibleFromState`: the same digest across processes.
- A cli test that `BucketPrefix` equals `datasphere.BucketNamePrefix`, gcs.go:28 and storagedeploy.go:1349. *(2026-12-01, M3b.5: built as `TestM3b5BucketPrefixIsTheOneFarCastMints`, which reads gcs.go's `bucketNamePrefix` from source and checks storagedeploy.go's `bucketNameShape`.)*

**Unwired** until M3b.13 and M3b.14. *(2026-12-01, M3b.5: nothing outside the package imports it but its own tests and one cli test, and only `_test` files import `gcloudtest`. It changes nothing any command does, and nothing ran against Google for it.)* *(2026-12-01, M3b.6: two more `cli` tests import it, `m3b6lines_test.go` and `m3b6paste_test.go`, and `cli`'s `main_test.go` imports `gcloudtest`; `allowedTestImporters` lists the four, and still no product file imports it ([the design's §18](adr-0024-design.md#18-amendments-from-m3b6s-build-2026-12-01)).)*

**Size.** About 1,000 product lines and 1,800 test lines (the fake about 500). *(2026-12-01, M3b.5: about 2,220 and 5,080, the fake about 1,610 and 700.)*

**Risks.**
- gcloud behaviour that is [unverified]: `--condition-from-file`, removing a conditional binding (`--all`), describe of soft-deleted objects. *(2026-12-01, M3b.5: still so. The blocks ran only against the fake, under macOS's `/bin/sh` and `/bin/dash` (the whole suite passes under each) with BWK awk and BSD grep, sort and mktemp, never in Cloud Shell or under gawk or mawk; the [inf] items the build added are listed at §9's Settles.)*
- The counts are fragile and slow in large projects. *(2026-12-01, M3b.5: they ran only against the fake, whose permission catalog is abbreviated to the permissions they look for and a few others [inf].)*
- The APIs are enabled before the counts, so "nothing created" holds but "nothing changed" does not (stated in the guide). *(2026-12-01, M3b.5: stated so in the guide's first step and the counts' stop line. A teardown has the reverse: where the IAM API is not enabled it stops, having changed nothing, and completes only after the operator enables that API, even in a project where nothing was created ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departure 15).)*

### M3b.6: the three lines, the settle rule and enrolment verification (unwired)

**Goal.** The paste, line and verify loop, proven end to end against the fakes before any command uses it. *(2026-11-26, M3b.1: the read-back is `CheckNamedProvider`, and once a role's verification has passed and is recorded where a resume reads it, the caller calls `EnrolmentVerified(r)`.)* *(2026-12-01, M3b.6: built 2026-12-01 and proven against the fakes alone, the block under `gcloudtest` and Google's answers from `kubetest`, by `TestSetupPasteThenVerify`; nothing ran against Google or in Cloud Shell, and no command calls the line parsers, the settle rule or `verifyEnrolment`. `verifyEnrolment` does not call `EnrolmentVerified`: its caller does, once the verification is recorded where a resumed command reads it.)*

**Changes.**
- **`setupblock/lines.go`: three line kinds,** each with a neutral versioned tag, a fixed field count, control characters refused and each field checked against its alphabet: *(2026-12-01, M3b.6: built so, under the rules of M3a's walked `m3aParseCoordinates`: the tag, then fields separated by single spaces, `-` for an absent one; at most one trailing newline removed; any byte outside 0x20 to 0x7e refused (a control character, CR, tab, a second line, non-ASCII); a leading, trailing or doubled space an empty field; the exact count; and the kind's tag, another kind's named as such. Each kind has a parser and a renderer, `Line()`. A refusal is a `LineError`, wrapping `ErrLine`, that names the kind of line, the field and the reason from closed sets (13 fields, 7 reasons) in fixed words, never a value or the line; a renderer's or a check's own bad input is `ErrInput`, naming the Go field. `lines.go` imports no devicekey ([the design's §18](adr-0024-design.md#18-amendments-from-m3b6s-build-2026-12-01)).)*
  - **The setup line** (`install`'s line back). Eight values: project, number, pool, reader provider, writer provider (absent on a reader-only setup), reader SA, writer SA, node SA (DES:1196). The project must equal `--project`, and every ID the drawn one. Plan A's six-field line dropped the provider IDs. *(2026-12-01, M3b.5: rendered behind the tag `s1`, nine fields, `-` for an absent writer provider (`SetupLineTag`, `AbsentField`), and `-` for the pool and both providers on the routes with no pool (`InstancePart`, `GoogleMadeKey`); this parser reads it as rendered, or the format changes in both places ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departure 4).)* *(2026-12-01, M3b.6: `ParseSetupLine` reads it so into `SetupLine`, "" for `-`, and accepts three patterns of the pool and the providers only: all present, the writer's provider absent (a reader-only setup), and all three absent (the routes with no pool). `CheckSetupLine(line, want)` is the check this bullet asks for: it holds every field but the number to `want`, "" meaning absent, and returns the parsed line, whose number is the one new value; a `want` with a number, or out of shape, is `ErrInput` and reads no line. The two providers of a line may not be equal, nor any two of its three accounts. `TestSetupLinesAgreeWithTheShell` holds the line that `Setup` (with a writer, and reader-only), `InstancePart` and `GoogleMadeKey` print under `gcloudtest` equal to the Go rendering.)*
  - **The device-coordinates line** (`device coordinates`, for a new machine). Project, number, pool, the three SA IDs and the region. The region is a dated amendment (N7), so a new machine finds its cluster with no project-wide list. *(2026-12-01, M3b.6: built as `DeviceCoordinates`, with `ParseDeviceCoordinates` and `Line()`: the tag `c1`, then the project, the number, the pool, the three account IDs, the region and, beyond this bullet, the cluster's name: nine fields, none absent. With the cluster's name a new machine finds its cluster from the line alone, whatever it names the instance locally; the line is a local paste between the operator's machines and reaches no Google object. The region's shape (at most 40 bytes, a zone refused) and the cluster's (1 to 40 characters, which every cluster name `install` makes fits) are [inf] ([the design's §18](adr-0024-design.md#18-amendments-from-m3b6s-build-2026-12-01)).)*
  - **The device line** (`device add`'s output, for `device known`). Provider IDs and their roles. *(2026-12-01, M3b.6: built as `DeviceLine`: the tag `d1`, then the pool and the reader's and the writer's provider IDs, four fields, the writer's `-` on a reader-only device. The roles are positional, the reader first, and the line carries the pool, so `CheckDeviceLine(line, pool)` refuses another instance's line; a pool out of shape is `ErrInput` and reads no line ([the design's §18](adr-0024-design.md#18-amendments-from-m3b6s-build-2026-12-01)).)*
- **Go vectors** in `cli/testdata/coordinates/`. The Swift copy follows at M3b.12. *(2026-12-01, M3b.6: one file, `cli/testdata/coordinates/lines.json`, produced by `TestM3b6LineVectors` and listed in `TestEveryVectorFileIsProduced`: the tags, the absent field, 120 parse entries (accepted lines with their values; refused ones with the line, field and reason codes, never English) and 16 check entries with their `want`. Every refusal a parser or a check gives is a vector, and the test holds the file to that list. `./check.sh` does not copy it yet.)*
- **`cli/settle.go`** ports `m3aWait`, `m3aNextTry` and `m3aPositive`: a 10-minute bound, waits of 5, 10, 20, 40 and 60 s, and a clock seam. *(2026-12-01, M3b.6: ported, with M3a's `m3aSettleBound`, `m3aSettleWaits` and `m3aClock`, under names of its own, the probe's copies staying as walked: `settleBound`, `settleWaits` (then 60 s each), `settleClock{now, sleep}`, `settleWait`, `settleNextTry`, which also returns why there is no next try, and `settle`. It tries at once and at least once, and ends at the first success, at once on a refusal its caller's rule does not retry, in `settleStopped` when the context ends or the sleep fails, or in `settleExpired` at the bound, which unwraps to the last try's error. `wallSettleClock` keeps Go's monotonic reading, since every mark is this process's own, where M3a's clock read UTC without one ([the design's §18](adr-0024-design.md#18-amendments-from-m3b6s-build-2026-12-01)).)*
- **`cli/enrolverify.go`: `verifyEnrolment(ctx, deps, ids, coords, clock)`.** *(2026-12-01, M3b.6: built so: `enrolmentDeps{federation}` is built by its caller, with no package-level default, so no new refusing seam; `enrolmentIDs{reader, writer}` holds identities its caller opened, the writer nil on a reader-only device; and `enrolmentCoordinates` holds the project, the number, the pool and the two accounts' IDs. Its input is checked before anything is sent, a refusal naming the input, kind `internal`, a caller's bug. Then every step's bound runs from one mark, read once the input is checked, and each step is tried at least once, its backoff starting at 5 s, where M3a's steps T1 to T4 shared their rounds ([the design's §18](adr-0024-design.md#18-amendments-from-m3b6s-build-2026-12-01)).)*
  - Per role, exchange and impersonate under the settle rule. *(2026-12-01, M3b.6: the reader first: one exchange at the role's own provider and one impersonation of its own account, through `NewFederatedCredential` with the leaf alone and `TokenSourceFor(cred, ScopesCluster)`. Tried again until the bound (`enrolmentRetries`): `kube.ErrTokenRefused`; `kube.ErrUnreachable`, kube's own 30 s cap on one call among it; and `kube.ErrIAMRefused`. Final at once: `ErrCredentialInvalid`, `ErrEndpointRefused`, `ErrUnsafeEnvironment`, `ErrUnreadable` and anything else; M3a's rounds also retried `ErrUnsafeEnvironment` and `ErrUnreadable`, which no IAM change turns. The caller's context ending stops it through the settle rule.)*
  - Then read this device's providers back as the reader: `GetProvider`, then `CheckProvider`. *(2026-11-27, M3b.3: `GetProvider` returns the answer's bytes, and its refusals wrap `ErrIAMRefused`, which no cli kind maps yet; this step maps it ([the design's §14](adr-0024-design.md#14-amendments-from-m3b3s-build-2026-11-27)).)* *(2026-12-01, M3b.5: the console guide tells the human to leave every display name empty, and to use the Cloud Shell block where a form will not save without one; whether the console requires a name is [unverified]. Open, for the operator: whether this read-back should accept a display name equal to the provider's ID, if it does ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departure 2).)* *(2026-12-01, M3b.6: as the reader, `NewIAMReader` on the reader's credential, the writer's never used for it: each role's provider is read under the settle rule, then held by `devicekey.CheckNamedProvider` (`CheckProvider` is probe-only, refused in shipped files) to its name, ACTIVE and enabled, no display name and no description, D3's mapping, the role's condition, its one anchor and no intermediate. A read that answers but does not match fails at once. `clusterKind` maps `ErrIAMRefused` row by row (401 `unauthorized`, 403 `forbidden`, any other `cluster_rejected`), with no new kind. Any display name is refused, `CheckNamedProvider` unchanged, and the operator's question stays open ([the design's §18](adr-0024-design.md#18-amendments-from-m3b6s-build-2026-12-01)).)*
  - The alerts `handshake_failure` and `decrypt_error` are retried within the bound, then reported. *(2026-12-01, M3b.6: built so: at STS they are a refused exchange, `kube.ErrTokenRefused`, and at IAM Credentials or IAM's API no answer, `kube.ErrUnreachable`; both are retried. `TestVerifyEnrolmentRetriesTheAlerts` answers the first connections at STS and at IAM's API with a raw TLS alert record of each. Whether STS answers a provider not yet applied with either alert at all is [unverified].)*
  - Errors name the field, never a body. *(2026-12-01, M3b.6: an `enrolmentError` names the role and the step (exchange, impersonation, "exchange and impersonation" for a token failure naming neither, read-back read, read-back) in fixed words only, kube's, devicekey's and the settle rule's, never a body, token, email, ID or number, and unwraps to kube's sentinel. A refused line names its field and reason, never a value.)*
  - The writer's identity is passed in, from `Enrol` or `OpenForEnrolment` at the caller. *(2026-12-01, M3b.6: so are both roles' identities: from `Enrol`, `AddRole` or `OpenForEnrolment` for a role being enrolled, and from `OpenForRead` for a reader already verified, as on `device add --role writer`, where the reader's verification runs again so the read-back has its credential. It opens no key.)*
  - The file is listed in `custodyImporters`. *(2026-12-01, M3b.6: listed. It opens no key and calls none of devicekey's watched functions, but it imports devicekey, so farcast links devicekey from this step, not from M3b.7; farcast still links no `setupblock`, `kubetest`, `gcloudtest` or rehearsal ([the design's §18](adr-0024-design.md#18-amendments-from-m3b6s-build-2026-12-01)).)*

**Owns.** R11: a provider accepted by the read-back whose trust store holds other than its one anchor, or whose condition names other than its one ID, shown end to end. *(2026-12-01, M3b.6: shown end to end by `TestSetupPasteThenVerify`, where a second anchor in the writer's trust store fails at the writer's read-back, and a condition naming more than the reader's ID, while it holds for it, at the reader's; and by `TestVerifyEnrolmentNamesTheFailure`.)*

**Tests.** `TestSetupPasteThenVerify` (Plan B):
1. `Enrol` into a temporary directory.
2. Render `Setup` and run it under `sh` with `gcloudtest`.
3. Load the fake's providers and bindings into `kubetest.Federation`. *(2026-12-01, M3b.6: through kubetest's new `SetProvider` and `ProviderSpec`, which store a provider in a shape other than D3's, the STS fake deciding its condition by `HoldsFor`: the fake's ACTIVE providers, the role IDs' `workloadIdentityUser` bindings and the reader's pool viewer grant, with bystanders of another pool or number not loaded.)*
4. Parse the printed line, and `verifyEnrolment` passes. *(2026-12-01, M3b.6: the line is checked by `CheckSetupLine` against the drawn values.)*
5. Mutated setups fail, each naming its field: a second anchor, a wrong condition, the writer bound to the reader SA, and a display name set. *(2026-11-27, M3b.3: kubetest's `AddProvider` stores D3's shape alone, so these mutants need a way to store another: a second anchor, intermediates, a display name or another condition ([the design's §14](adr-0024-design.md#14-amendments-from-m3b3s-build-2026-11-27)).)* *(2026-12-01, M3b.6: built so, each failing at its role and step: a second anchor in the writer's trust store, edited in the block's here-document, at the writer's read-back ("trust store"); a condition naming more than the reader's ID while it holds for it, at the reader's read-back ("attribute condition"); the writer bound to the reader's account, edited in the block, at the writer's impersonation, at the bound; and a display name, at the reader's read-back ("display name"). `gcloudtest` models neither a display name nor the ID a condition holds for, so both are set at load, not by a pasted block; it keeps intermediates only as a count, so the loader fails on one, and `TestVerifyEnrolmentNamesTheFailure` refuses an intermediate instead.)*

Also: the line vectors, and every line refused for a foreign project, foreign IDs, a bad tag or a control character. *(2026-12-01, M3b.6: built: the vectors hold every refusal a parser or a check gives (each kind's empty line, control bytes, tags, separators and counts, every field's shape, every absence and presence each kind refuses, each duplicate, each mismatch), and the test holds the file to that list, and `CheckSetupLine` and `CheckDeviceLine` refuse a foreign project, foreign IDs or another instance's pool as a mismatch. Also built: `TestVerifyEnrolmentPasses`, `TestVerifyEnrolmentNamesTheFailure`, `TestVerifyEnrolmentSettles`, `TestVerifyEnrolmentRetriesTheAlerts`, `TestVerifyEnrolmentRefusesItsInput`, `TestVerifyEnrolmentRetriesBySentinel`, `TestSettleSchedule`, `TestSettleEndsEarly`, `TestSettleStopsWithItsContextOrSleep` and rows of `TestClusterKindIsFoundByErrorsIs`. Over 370 overlay mutants ran across the build and three review rounds, and every survivor that is not equivalent is killed by a test added after it.)*

**Size.** About 400 product lines and 900 test lines. *(2026-12-01, M3b.6: about 1,000 new product lines (`lines.go` 589, `settle.go` 126, `enrolverify.go` 286) and about 200 changed (kubetest about 125 net, `kinds.go` 41 net); about 3,100 new test lines and about 650 changed.)*

### M3b.7: the cli role opener, every record naming its routes, and the reader on the certificate route

**Goal.** *(2026-12-02, M3b.7: built 2026-12-01 to 2026-12-02 on M3b.6, the first M3b step wired into commands, and not walked: nothing ran against Google, a cluster or Cloud Shell, and every test is offline, against kubetest's loopback fakes under a network guard. Certificate-route records are made only by test fixtures until M3b.14, so for an operator three things change: records name their routes, a record an earlier farcast wrote is refused, and a blank installer key's refusal reads differently ([the design's §19](adr-0024-design.md#19-amendments-from-m3b7s-build-2026-12-01-to-2026-12-02)).)*
- One route-aware place opens a role. *(2026-12-02, M3b.7: `openRole`, in `cli/identity.go`: every cluster client takes its credential from it, on the route the instance's record names for the role.)*
- Cluster reads, and plans under `--plan` and `--confirm`, run as the federated reader. *(2026-12-02, M3b.7: built against the fakes for `world`, `ps`, `costs`, `usage` and `logs`, and for the plans of kernel deploy, storage deploy, storage key pin, storage key rotate, build and run's deploy plan. Unless the writer is on `google_made_key`, the installer-key Google reads of kernel deploy's, storage deploy's, build's and run's deploy plan then refuse, and under `--confirm` storage key pin and rotate stop at the writer's M3b.8 refusal.)* *(2026-12-04, M3b.8: under `--confirm` storage key pin and rotate no longer stop: after the comparison they open the federated writer and go on. `run`'s deploy plan is no longer computed on such a record: `run` is refused in `googleAPIRefused`'s words before anything is opened, in every run but `--plan`.)* *(2026-12-06, M3b.9: in `googlePlanRefused`'s words since M3b.9, M3b.11's text on the certificate route.)*
- Every record names its routes. *(2026-12-02, M3b.7: built, and every command that loads a record refuses one that names none.)*

**Changes.**
- **New file `cli/identity.go`: `openRole(env, ref, role, consent, purpose)`.** It returns the `kube.Credential` and `*kube.RoleTokens`. Its seams: *(2026-12-02, M3b.7: built as `openRole(r clusterRef, purpose)`, the role in `r.Identity`, with `openRoleAt(r, mode, purpose)` for openCluster's step 4, which has the endpoint's mode; it takes no consent, which is M3b.8's. It returns the `kube.Credential` alone: the `kube.RoleTokens` return comes with M3b.9, which first needs Google token sources (departure). It replaces `readerCredential` and `writerCredential` as openCluster's step 4, both kept as thin wrappers over it, which the walk-tagged files call. The purposes are read, plan, verify and write, and a fifth, state, for the stat-only gate (departure).)* *(2026-12-04, M3b.8: it now takes the consent, as `clusterRef.Consent`, which `writerConsent` alone gives; a writer asked for without one is refused first within `openRoleAt`, kind `internal`.)* *(2026-12-06, M3b.9: it did not come: `openRole` still returns the `kube.Credential` alone, and the writer's role source wraps it, resolving its tokens through `kube.TokenSourceFor` (departure, M3b.9's section).)*
  - `identityOpener` over devicekey, which records each purpose asked for, because devicekey's reads bypass `ObserveReads`; *(2026-12-02, M3b.7: `identityOpener(dir, role, purpose)` opens the instance's identity store; its default, `devicekey.Open`, stats only and ignores the role and the purpose, which a test's replacement logs. cli's store interface holds `RoleState` and `OpenForRead` alone, with no writer opener.)* *(2026-12-04, M3b.8: it gains `OpenForWrite`, which only `certificateWriterCredential` calls, after consent.)*
  - `newFederation`; *(2026-12-02, M3b.7: its default is `kube.NewFederation`; only test code reaches `kube.NewLoopbackFederation`.)*
  - both refused in tests. *(2026-12-02, M3b.7: both refused in `refusingdefaults_test.go`.)*
- **The reader on the certificate route:** *(2026-12-02, M3b.7: built in this order: `config.CheckedIdentity`; a reader block recorded, which holds the grant; its email equal to `config.ServiceAccountEmail` of the reader account in the project; `GrantedAt`, or `Verifying` for reader grant's own check; `kube.Audience(number, pool, the reader's provider)`; the instance's identity directory; the cache; the federation; the store and `OpenForRead(crypto/rand, now)`, which may renew the reader's leaf in `identity/reader/` (N10); `kube.NewClientIdentity([leaf], signer)`; `kube.NewFederatedCredential(federation, audience, identity, email, kube.Reader)`. One credential per role per identity store per process (D5.1), for this route only, under one mutex; refusals are not cached, and the record's checks run before the cache is looked up.)*
  1. `CheckedIdentity`;
  2. `devicekey.Open(InstanceIdentityDir).OpenForRead`; *(2026-12-02, M3b.7: through the `identityOpener` seam. devicekey's and config's texts are never returned, since they carry absolute paths: `identityStoreRefused` refuses in fixed words naming the instance, the role and the step.)*
  3. `kube.NewClientIdentity([leaf], signer)` (S1);
  4. `NewFederatedCredential(Audience(number, pool, readerProvider), reader email)`.
- **The fallback routes:** `reader.key` and `credentials.yaml`. The writer on the certificate route is the pinned refusal (§4). *(2026-12-02, M3b.7: built: the writer on `google_made_key` reads the installer's key from `credentials.yaml` (`installerKeyCredential`), as before, and the reader on `uploaded_key` reads `reader.key`, its texts byte-identical. The writer on the certificate route is refused in §4's words exactly, without "nothing was sent", since the reader's reads come first under `storage key pin --confirm`, `storage key rotate --confirm` and `run --confirm` of the fetch plan; on `uploaded_key` it opens from M3b.17, on `public_key` from M3b.18, on none or with no writer entry "instance %q's record names no writer on this machine", and on any other route it "is not one farcast opens". The reader on none keeps "instance %q has no reader identity; run 'farcast reader init %s'"; on `public_key` it opens from M3b.18, and any other route is not one farcast opens, each with "nothing was sent".)* *(2026-12-04, M3b.8: the certificate route's writer now opens after consent (M3b.8's section). On none or with no writer entry the refusal now reads "instance %q's record names no writer on this machine; 'farcast device add %s --role writer' adds it, from M3b.16".)*
- **Every record names its routes from this step.** *(2026-12-02, M3b.7: through config's new `RouteOf(role)` and `SetRoute(role, route)`, which upserts a role's route and drops its provider and anchor.)*
  - M2's `install` writes the writer as `google_made_key`. *(2026-12-02, M3b.7: and the reader as `none`.)*
  - `reader init` and `reader record` write the reader as `uploaded_key`. *(2026-12-02, M3b.7: built so. Both refuse, before they write anything, a reader on any route but none and `uploaded_key`, not the certificate route alone (departure): on the certificate route "instance %q's reader is on the certificate route; reader init makes an uploaded key, the fallback route; nothing was changed", and reader record's own; on any other in the route's words; all `credential_missing`. The same check inside the record's update refuses a route changed while the command ran.)*
  - The rehearsal's layout (rehearsal/layout.go:210-231) does the same. *(2026-12-02, M3b.7: it writes the reader as `uploaded_key` and the writer as `google_made_key`, and refuses a rehearsal made before M3b.7: "this rehearsal was made before ADR 0024 M3b.7 named its record's identity routes; start a new one in a new directory". The routes are set in its record, at layout.go:264-267; the writer's key block that rehearsal/layout.go:210-231 named is now :214-235.)*
  - A record with no `Identity` is refused with §4's fixed message. *(2026-12-02, M3b.7: by `checkRecordIdentity`, in `recordNamed` and beside it, in openCluster's step 1 and in `openRoleAt`, `credential_missing`, quoting the name the operator gave, never the record's own name field. The words are "instance %q's record names no identity route; a farcast before M3b.7 wrote it, and that is not supported; nothing was sent", "before M3b.7" where §4 had "before M3b", and, for an identity `config.CheckedIdentity` refuses, `instance %q's record of its identity is refused (%v); nothing was sent`, with config's words naming the field. `instances` lists such a record by its entry's error; `world` refuses it in all five sections, spend included, before its kernel check, and dials nothing; keeper's cross-instance scans fail closed on it; the reader commands check the name first. The check is not in `config.LoadInstanceMetadata`, which the record's own writers use (departures).)* *(2026-12-04, M3b.8: both now end without "; nothing was sent", for either role, their kind and other words unchanged, since `recordNamed` also runs on a record re-read after writes: storage deploy's after the bucket is minted, rotate's under `--confirm`.)*
  - The fixtures move to one helper, `writeTestInstance(t, routes)`. *(2026-12-02, M3b.7: built as `setTestRoutes`, in `m3b7fixture_test.go`, beside the existing root fixtures, which gained routes, not as one `writeTestInstance(t, routes)` replacing them (departure).)*
- **`clusterref.go`.**
  - `openCluster`: step 1 checks per route, and step 4 goes through `openRole`. *(2026-12-02, M3b.7: step 1 keeps the reader's `checkedReader`, now route-aware, and the writer's name check, then `checkRecordIdentity`; step 4 is `openRoleAt`.)*
  - `readerCredential` keeps `GrantedAt` and `Verifying` on every route. *(2026-12-02, M3b.7: kept on both routes the reader opens: the uploaded-key and the certificate route each refuse a reader with no `GrantedAt` unless `Verifying`, with `grantRemedy`'s remedy.)*
- **The reader commands.**
  - `readerSubjectShape` (readerrbac.go:79-80) accepts the recorded random reader email. *(2026-12-02, M3b.7: it accepts, in either mode, the drawn reader account, `[a-z]` and 29 of `[a-z0-9]`, at a project's service-account domain, which `readerSubject` holds equal to the account the record names.)*
  - `grantableReader` needs no `KeyID` on the certificate route. *(2026-12-02, M3b.7: built so. `reader grant` refuses a reader on a route openRole refuses (public_key, google_made_key, any other) in openRole's words before anything is opened. On the certificate route its refusals, the read failure, the propagation timeout, not read-only and withdrawn, name "the reader account the record names", though the 401 or 403 the propagation timeout wraps keeps the API server's message, which for an RBAC 403 names the email (M3b.12), while the plan's reader fact, the prompt and the result keep the email on every route, because the RBAC binding the operator consents to names that account and the plan's digest covers it (decision); and there it stops at the writer's M3b.8 refusal.)* *(2026-12-04, M3b.8: it no longer stops there: after its question, or `--confirm`'s comparison, it opens the federated writer and applies the RBAC as it. With no terminal it checks the writer's endpoint and record first, and refuses a writer this machine could not open before its usage error.)*
  - `derivedReader` and `checkedReader` become route-aware. *(2026-12-02, M3b.7: `checkedReader`, `recordedReaderIsDerived` and `readerSubject` became route-aware: on the certificate route the reader's email is the record's reader account in its project, in either mode, and no key id is read. `derivedReader` stays the uploaded-key route's rule, which only that route reaches.)*
  - `reader init` and `reader record` refuse a certificate-route reader. *(2026-12-02, M3b.7: and a reader on any route but none and `uploaded_key`, above.)*
- **`instances` `readerStateOf`, on the certificate route,** is stat-only, through `Open` and `Roles`, and never calls `OpenForRead`. *(2026-12-02, M3b.7: built through the store's `Open` and a new stat-only `Store.RoleState(r)` in devicekey (`certificateReaderState`), not `Roles`: it makes the reader-role check `OpenForRead` makes (`requireRole`), opens no key and reads no file, and the custody scan classifies it unwatched. The plan gates use it too, and it judges the reader role alone, so a writer's interrupted renewal blocks neither the gate nor openRole (departure).)*
  - `key_missing` means this device holds no reader role. *(2026-12-02, M3b.7: also when the record holds no reader, or this machine holds no identity store for the instance.)*
  - `not_granted` and `granted` come from `GrantedAt`.
  - `ErrUnsafeMode` becomes the entry's error. *(2026-12-02, M3b.7: in fixed words naming no path (`stateRefused`), `credential_missing`, as are the reader's own interrupted anchor renewal and a permission failure; `instances` shows any reader state it cannot tell as `record_unreadable`.)*
  - The words do not change, so Swift does not move here. `readerRemedy` becomes route-aware. *(2026-12-02, M3b.7: the five words do not change, and Swift did not move. On the certificate route `key_missing`'s remedy names no command: "this machine holds no reader keys for it on the certificate route; they are made when this machine is enrolled, from M3b.14 and M3b.16", or, with no reader block, "its reader on the certificate route is not recorded on this machine; this machine's enrolment records it, from M3b.14". The reader flow's remedies are also keyed on whether this machine opens the writer (`writerOpensHere`: the writer on `google_made_key`), and where it does not they say what the command does and when (`writerStep`): `grantRemedy`, `readerRemedy`'s last steps, the plan gates' and run's terminal clause, the RBAC 403's "'farcast reader grant %s' binds the reader again", the ServiceAccount read's "'farcast reader grant %s' adds that read", `kernel meter` for a namespace the reader cannot read, reader grant's own refusal with no terminal and `meteredReaderNote`'s warning. A reader on `public_key`, or on any route openRole refuses but none, is refused in openRole's words.)* *(2026-12-04, M3b.8: `writerOpensHere` now also holds for the certificate route, and `writerStep`'s certificate clause is gone, so there these remedies read as on `google_made_key`; its none clause now names 'farcast device add %s --role writer', from M3b.16. The plan gates' and run's terminal clause gave way to `readerGateClause`'s, keyed per command and record (M3b.8's section).)*
- **`kinds.go` `clusterKind`** maps by `errors.Is` and prints no devicekey text, which carries absolute paths: *(2026-12-02, M3b.7: mapped in `identity.go` instead (`identityStoreRefused`), since the store's errors never reach `clusterKind`: fixed words naming the instance, the role and the step, wrapping one sentinel of cli's (departure). No kind is new; cli kinds `storage.ErrCertificateRoute` and `storage.ErrWriterRoute` `credential_missing`.)*
  - `ErrNoRole`, `ErrUnsafeMode`, `ErrInconsistent` and `ErrRenewalInterrupted` map to `credential_missing`; *(2026-12-02, M3b.7: so, with a missing file, `fs.ErrPermission`, a failed renewal write's EACCES among it, and `config.ErrUnsafePath`.)*
  - `ErrAnchorExpired` maps to `credential_refused`, until M3b.12 gives it its own kind. Only fixtures reach it before then; *(2026-12-02, M3b.7: through a new cli sentinel, `errCredentialRefused`, which `clusterKind` kinds `credential_refused`.)*
  - `ErrNoConsent` maps to `internal`; *(2026-12-02, M3b.7: so, with anything else.)*
  - `ErrTokenRefused` maps to `credential_refused`; *(2026-12-02, M3b.7: unchanged: this row and the next were `clusterKind`'s before M3b.7, and kube's refusals keep their words.)*
  - `ErrUnreachable` maps to `cluster_unreachable`, naming the step.
- **`worlddoc.go` `scrubMessage`** also scrubs the federated reader email, the number, the pool, and the provider and role IDs. *(2026-12-02, M3b.7: it replaces the recorded reader's email in any case, and any account by its shape; the record's identity values (the pool, the three accounts, the condition's title and every provider); the project number where no digit stands beside it, a %XX escape's digit not counting; and a Workload Identity principal's subject, a role ID, which the record does not hold, by its place in the principal (departure), its separators literal, percent-encoded at any depth, JSON-escaped or in any case. Its limits: a composition of those forms, a JSON-escaped principal then percent-encoded, is not matched, and the identity values are replaced case-sensitively.)*
- **`world`'s Usage (world.go:103-116) and README :1671** state what each refresh now sends (STS, IAM Credentials). They also say the reader leaf may renew in local files (N10). *(2026-12-02, M3b.7: `world`'s Usage says that on the certificate route a refresh makes an mTLS exchange at Google's STS presenting the reader's leaf, then asks IAM Credentials for the account's token with generateAccessToken, then reaches the API server; that opening the reader may renew its leaf in this machine's identity store, which changes nothing in the cloud or the cluster (N10); and that a record it refuses is refused in every section, the seal skipped where no keyholder is deployed, with nothing dialled. The help texts of planUsage, build, kernel deploy, storage deploy, run and instances changed too, and those of storage key pin and storage key rotate gained, after their `--plan` paragraph, the reader's mTLS exchange on the certificate route and the leaf's possible renewal.)*
- **Custody.** `custodyImporters` gains `cli/identity.go`, and `TestNothingShippedImportsDevicekey` changes: farcast now links devicekey. *(2026-12-01, M3b.6: farcast links devicekey already, from M3b.6's `cli/enrolverify.go`, which `custodyImporters`, and so `TestNothingShippedImportsDevicekey`, already admits; this step adds `cli/identity.go` beside it.)* *(2026-12-02, M3b.7: `custodyImporters` lists `cli/identity.go` beside `cli/enrolverify.go`, and `RoleState` is classified unwatched (`custodyUnwatched`, with its reason). kube's identity-path files run nothing at package initialisation, so linking them leaves farcast's start-up unchanged.)*

**Owns.** R5: a read command or a plan that opens a writer key, exchanges the writer leaf, or impersonates the writer. *(2026-12-02, M3b.7: tested against the fakes by three new functions beside the existing ones (departure), below. Four read-only review rounds, each finding verified refute-first, and four fix rounds ran; over 400 overlay mutants and pre-fix overlays ran across the build and the reviews, every survivor that is not equivalent is killed by a test added after it, and no review found a security property broken.)*
- `TestWorldNeverOpensAWriterCredential` gains: *(2026-12-02, M3b.7: built as a new function, `TestWorldNeverOpensAWriterCredentialOnTheCertificateRoute`.)*
  - the purpose log, reader only; *(2026-12-02, M3b.7: the store seam's log holds only the reader's calls: its open and `OpenForRead`, and, for the plans and for the `instances` run the world test makes first, the open and `RoleState` that tell the reader's state.)*
  - `Federation.Requests`, with no writer audience and no writer SA; *(2026-12-02, M3b.7: the fake federation saw no writer audience and no writer account.)*
  - a mode-000 `writer/`. *(2026-12-02, M3b.7: `identity/writer/` at mode 000 is never read, and `credentials.yaml` is never read on the certificate route.)*
- `TestReadCommandsPresentOnlyTheReaderToken` covers `world`, `ps`, `costs`, `usage` and `logs`. *(2026-12-02, M3b.7: built as a new function, `TestReadCommandsPresentOnlyTheReaderTokenOnTheCertificateRoute`, over the same five.)*
- New `TestPlansOpenOnlyTheReaderKeys`, under `--plan` and `--confirm`, covers kernel deploy, storage deploy, storage pin, storage key, build and run. *(2026-12-02, M3b.7: built so, over kernel deploy, storage deploy, storage key pin, storage key rotate, build and run's deploy plan.)*

**Size.** About 600 product lines and 1,300 test lines, with fixture churn. *(2026-12-02, M3b.7: about 1,660 product lines, `identity.go`'s 634 new and about 1,030 added and 270 removed across 39 files (32 cli files, config, devicekey's `store.go`, with `RoleState`, and `doc.go`, `storage.Open`, the rehearsal's layout, and comments in kube's `doc.go` and `federated.go`); about 7,500 new test lines in 11 files, and about 330 changed in 22 tracked test files. No testdata vector and no Swift file changed. The gates passed: `go vet` with and without the integration, walk and realapi tags, golangci-lint with no issue, every affected package with `-race` under a network guard, and `./check.sh` on the dev Mac on 2026-12-02.)*

**Risks.**
- Concurrent silent reader-leaf renewal across processes. It self-heals (store.go:662-665) and is untested across processes. *(2026-12-02, M3b.7: still untested across processes. Within one process `openRole` builds the reader's credential once per identity store, under one mutex, so the leaf is opened, and may be renewed, once per process when the open succeeds.)*
- Absolute paths reaching output. *(2026-12-02, M3b.7: devicekey's and config's texts are never returned: `identityStoreRefused` and `stateRefused` refuse in fixed words naming no path.)*

### M3b.8: consent, then the writer (cluster)

**Goal.** In every route and every command, the writer opens only after consent. On the certificate route, cluster writes run as the federated writer. *(2026-12-02, M3b.7: what this step takes from M3b.7: the certificate route's writer refusal, which it replaces; `writerOpensHere` and `writerStep`, which key the reader flow's remedies on whether this machine opens the writer, and so change when the certificate route's writer opens; the writer workflows' remedies M3b.7 left (Texts, below); and reader grant's stop at the writer's refusal ([the design's §19](adr-0024-design.md#19-amendments-from-m3b7s-build-2026-12-01-to-2026-12-02)).)* *(2026-12-04, M3b.8: built 2026-12-02 to 2026-12-04 on M3b.7, and not walked: nothing ran against Google, a cluster or Cloud Shell, and every test is offline, against kubetest's loopback fakes and the fake federation under a network guard. Every one of the 13 commands that write to a cluster now opens its writer only after the command's consent, on every route. On the certificate route the writer opens and cluster writes run as the federated writer, while every command that also calls Google is still refused there before anything of the writer opens, until M3b.9 to M3b.11. Certificate-route records are made only by test fixtures until M3b.14, so what an operator meets is on the records `install` and `reader init` write, the writer on `google_made_key`: the order, the questions, the no-terminal refusals, the plans' facts and digests, and several texts change. Of what it took from M3b.7: the refusal is gone; `writerOpensHere` and `writerStep` treat the certificate route as `google_made_key`; `reader grant` applies as the federated writer; and of the writer workflows' remedies it keyed those that name `storage key pin` or `storage key rotate` as a step, leaving the others to M3b.9 to M3b.11. Its departures from this section are listed in [the design's §20](adr-0024-design.md#20-amendments-from-m3b8s-build-2026-12-02-to-2026-12-04).)* *(2026-12-06, M3b.9: on the certificate route `toolchain` now runs as the federated writer after its consent; the deploy commands and `build` stay refused there, in M3b.11's words, until M3b.11, and storage, secrets and `release` until M3b.10. Of the writer workflows' remedies M3b.9 rewrote the no-registry remedy of `toolchain`, `build` and `run` and removed `msgNoRegistryRecorded`'s, the break-glass refusal's staying ([the design's §22](adr-0024-design.md#22-amendments-from-m3b9s-build-2026-12-05-to-2026-12-06)).)*

**Changes.**
- **Consent.**
  - consent.go splits `consentNone` into `consentAsk` and `consentYes`. *(2026-12-04, M3b.8: built so: `consentAsk`, the zero value, is a run with none of `--plan`, `--confirm` and `--yes`; `consentPlan` and `consentConfirm` are unchanged, and `planAnswer` is either of them. Every use of `consentNone` was reassigned by what it meant, and `kernel meter` and `kernel confirm` take `--yes` as their consent.)*
  - One helper, `writerConsent(mode, answered)`, is the only `GiveConsent` site. It maps `--confirm` after the comparison to `ConsentConfirmed`, a terminal yes to `ConsentAnswered`, and `--yes` to `ConsentYes` (Q24). *(2026-12-04, M3b.8: built as `writerConsent(m consentMode, answered bool)`, anything else the zero value, at 34 product call sites, which a review found each after its command's question, after the plan comparison, or under `--yes` alone. It maps the mode only: what `--yes` never covers stays in each command's own refusals, `reader grant`, `git-credential set` and `rm` and `storage deploy --grant-bucket` refusing `--yes` before anything is opened, `run --yes` at the spending limit refusing after the fetch and before any deploy write, and `--embedded`'s skew refusal coming after the plan's reads, before anything is pushed. "`--yes` never selects fallback 3" is read as `install`'s choice of route (M3b.14).)* *(2026-12-06, M3b.9: 38 now. M3b.9 adds four, each after its command's consent: three for the registry's ensure, `realizeWorkloadImages`'s for `connect` and `redeploy`, `kernel deploy`'s, and `storage deploy`'s at the top of `deploy`; and `toolchain`'s writer source, after its question or `--yes`. `TestNoGoogleWriteBeforeConsent` finds no writer's provider opened before the last answer.)*
- **The writer.**
  - `clusterRef.Consent`; `openReady`, `openReadyAt` and `openConfirmed` (fatline.go:712-770) take it. *(2026-12-04, M3b.8: built so, `readyWriter` too; `openConfirmed` also takes the mode, which chooses `confirmedCluster`'s words (departure). So that no shipped seam opens a writer with a zero consent, `recheckPlanned` takes the mode and the pin's scope helpers the consent, and connect's `ensureIdentity`, unreachable for a connected instance, passes `consentYes`.)*
  - `writerCredential`: *(2026-12-02, M3b.7: `writerCredential` is a thin wrapper over `openRole(r, purposeWrite)`, which the walk-tagged files call; the writer's routes are decided in `identity.go`'s `openRoleAt`: on `google_made_key`, `installerKeyCredential` over `loadInstallerKey`; on the certificate route, the refusal "instance %q's writer on the certificate route opens from M3b.8". cli's identity-store interface has no writer opener yet.)* *(2026-12-04, M3b.8: it stays that wrapper, now with the ref's consent; the refusal quoted here is removed, and the identity-store interface gains `OpenForWrite`.)*
    - on the certificate route: `OpenForWrite(consent)`, then the federated writer. A zero consent gives `ErrNoConsent`, and nothing is opened; *(2026-12-04, M3b.8: built as `certificateWriterCredential`, in this order: `config.CheckedIdentity`; the writer account's email in the project; `kube.Audience(number, pool, the writer's provider)`; the instance's identity directory; the role cache's lock and the cache; `newFederation`, whose environment is checked before any key is opened; `identityOpener(dir, kube.Writer, purpose)`; `OpenForWrite(consent, crypto/rand, now)`, which may renew the writer's leaf in `identity/writer/`, only then; `kube.NewFederatedCredential` with `kube.Writer`; one credential per role per identity store per process. A zero consent is refused first within `openRoleAt`, after only its checks that a record and a role were given, and before the record's identity, the cache, the federation, the store or `credentials.yaml`: `devicekey.ErrNoConsent`, kind `internal`, "instance %q's writer was asked for before the command's consent; nothing of it was opened". Through `openCluster`, the endpoint, the record and `cluster-ca.crt` are checked before it.)*
    - on fallback 3: the cluster writer reads `credentials.yaml` only after consent. D5's installer-minted reads are the pinned exception until M3b.11 (§4). *(2026-12-04, M3b.8: built so: `installerKeyCredential` reads it only when the writer opens, after consent, and before a question `writerReadyHere` stats it (`config.Dir.InstanceCredentialsExist`), reading no key. One Google write besides D5's reads mints from it before consent, until M3b.9 (departure): a registry the record does not name is ensured before the question, by connect and redeploy in a terminal and on the granted paths of kernel deploy and storage deploy. A test-only hook, `installerKeyRead`, nil in production, counts the key's opens (departure).)* *(2026-12-06, M3b.9: ended: no command ensures a registry before its consent; the ensure runs once, as the writer, after it.)*
- **The twelve sites reorder** to the `openConfirmed` shape: the plan, then the question, then the writer and its uid comparison. *(2026-12-02, M3b.7: on the certificate route `storage key pin --confirm`, `storage key rotate --confirm` and `run --confirm` of the fetch plan recompute the plan as the reader, an exchange at Google's STS and an IAM Credentials call among it, then stop at the writer's refusal, and `reader grant` stops there too; under `--plan` and `--confirm`, kernel deploy, storage deploy, build and run's deploy plan are refused at their installer-key Google reads, after their cluster reads as the reader (§4's M3b.9 row).)* *(2026-12-04, M3b.8: built at every writing site of the 13 commands. `--plan` is unchanged. `--confirm` recomputes, compares, then opens the writer (`ConsentConfirmed`), then makes its checks and the writes. In a terminal the plan, then the question, then the writer (`ConsentAnswered`); where the reader read the plan, the writer's `farcast-system` uid must be the plan's, refused `plan_changed` in an interactive run's own words, "run the command again to review the new plan" (departure). Under `--yes` the writer opens at the start where the plan reads the cluster, or where the command opened it before. `run` asks before its billed fetch Job, and its writer opens only after that yes (departure). The stops M3b.7's note names are gone: `storage key pin --confirm` and `storage key rotate --confirm` go on as the federated writer, `reader grant` applies as it, and `run` on such a record is refused before anything is opened, its fetch plan's `--confirm` included (departure).)*
  - connect.go:345, redeploy.go:217, build.go:369/373, run.go:364 *(2026-12-02, M3b.7: build.go's are now :377/:381 and run.go's :379; connect.go's and redeploy.go's did not move.)*
  - kernel.go:356/360, storagedeploy.go:407, storagepin.go:770, storagekey.go:565 *(2026-12-02, M3b.7: these are now kernel.go:364/368, storagedeploy.go:416, storagepin.go:775 and storagekey.go:570.)*
  - gitcredential.go:587, readergrant.go:305, kernelmeter.go:180, kernelconfirm.go:189 *(2026-12-02, M3b.7: readergrant.go's is now :318; the other three did not move.)* *(2026-12-04, M3b.8: `kernel meter`, `kernel confirm`, `storage key pin`'s raise and connect's resume, which asked nothing, now ask, and `--yes` is their consent; with neither a terminal nor an answer they are refused, so a scheduled `kernel confirm` passes `--yes` (departure). A report, a no-op, an empty window, `connect --status` and a reconnect still ask nothing.)*
- **The interactive shape (N1's default).** *(2026-12-04, M3b.8: built at that default, for the commands whose plan reads the cluster: kernel deploy, storage deploy, build, run's deploy plan, storage key pin, and storage key rotate with a keyholder deployed. Before its question, every terminal run that will open the writer refuses a writer this machine could not open (`writerReadyHere`): the recorded endpoint, the record and `cluster-ca.crt` as the writer's open checks them, the writer's route, and the writer's key by a stat, opening nothing of it. `kernel meter`, `kernel confirm`, `storage key pin` and `storage key rotate` with a keyholder do so in every run but `--plan` and `--confirm`, `--yes` included, and `reader grant`, `git-credential` and `redeploy` before their no-terminal refusals. A key present and unusable is found after the yes (departure).)*
  - The plan is read as the granted reader. *(2026-12-04, M3b.8: built so: in a terminal the plan is read as `--plan` reads it, its usual lines printed without a digest or a confirm line, a blocked plan refused, and the questions asked; after the yes the writer opens and the command does the plan as `--confirm` does: the uid comparison, the pin where the plan read it, the plan's decisions. Kernel deploy and storage deploy ensure a registry the record does not name before the question (departure, until M3b.9).)* *(2026-12-06, M3b.9: ended: their plans name a registry to be created, which the run says before its question, and the writer creates it after the yes.)*
  - Where this device holds a reader role that is not yet granted, a plan that reads the cluster is refused, naming `reader grant`. connect's, redeploy's, `reader grant`'s and `git-credential`'s plans read no cluster and are unaffected. *(2026-12-02, M3b.7: built for `--plan` and `--confirm`: the gates (`requireGrantedReader`, `requireRunReader`) tell the reader's state by a stat, and their remedies name `reader grant` as a step to run only where this machine opens the writer (`writerOpensHere`, the writer on `google_made_key`); elsewhere they say "'farcast reader grant %s' verifies it" and when (`writerStep`: " from M3b.8, when the writer on the certificate route opens"), and drop the terminal clause. Both change when this step opens the certificate route's writer.)* *(2026-12-04, M3b.8: built for an interactive run too: a reader route whose reader is not granted is refused before any key or client is opened, `credential_missing`, "'farcast %s' reads the cluster as instance %q's reader before it asks, and that reader's state is %s; %s%s" (run's says it computes the deploy plan, and ends "Nothing was written."), and a reader on a route openRole refuses is refused in openRole's words. `storage key rotate` is the exception: it says the pin was not read, asks, and reads the pin as the writer after the yes (A23-45's tolerance, departure); with a keyholder deployed it refuses a writer route this machine does not open before its question, in every run but `--plan` and `--confirm` (departure). M3b.7's terminal clause gave way to one keyed per command and record (`readerGateClause`): ", or run it with --yes" where a `--yes` run gets past the gate, ", or run it with --yes or in a terminal" where, besides, the refused run was `--plan` or `--confirm` and the record names no reader route, and none otherwise (departure); `writerStep`'s certificate clause is gone. connect's and redeploy's plans read no cluster, but read the registry with the installer's key, and in a terminal ensure one the record does not name before the question; `reader grant` opens its verifying reader before its question.)* *(2026-12-06, M3b.9: connect's and redeploy's plans no longer ensure before the question: on a record that names no registry they plan one to be created, with no lookup.)*
  - Where the instance has no reader route at all (fallback 3 without fallback 2), the command shows a summary from the record alone. The summary says its live reads were not made. Then it asks, and the writer reads and acts after the yes. *(2026-12-04, M3b.8: built so (`askSummary`): the summary shows what the record and this machine's files tell (storage deploy's lists the keyring mint on a first deploy where this machine holds no `keys.yaml`; storage key pin's states no pin fact, a notice in its place), a line naming the writer's route, and `msgNoReaderRoute`, which says the cluster was not read. No Google call is made before the question. Its yes stands for the cost question, or the command's existing one; once given, the plan is computed as the writer, a blocked plan refused with nothing written, and every remaining question, those `--yes` never covers among them, put from the real plan (departure). A change found past that plan is refused as under `--yes`: `internal`, its message alone (departure).)*
  - `--yes` opens the writer at the start. `planRead` (clusterref.go:309-314) follows. *(2026-12-02, M3b.7: `planRead` is now clusterref.go:394-399, and takes the record in place of the instance's name.)* *(2026-12-04, M3b.8: built so, with `ConsentYes`, and the plan's reads are then the writer's. `planRead` and those reads are keyed on which identity made them, no longer on the mode: one made as the writer is returned unchanged. Under `--yes` a command that also calls Google is refused in `googleAPIRefused`'s words before anything of the writer opens, on every writer route but `google_made_key` (departure).)* *(2026-12-06, M3b.9: the deploy commands and `build` are now refused in `googlePlanRefused`'s words, M3b.11's text on the certificate route; `toolchain` is not refused there, and opens the federated writer under `--yes`.)*
- **A new plan fact, `identity_route`,** in every cluster-writing plan, bound into the digest. Fallback 3's line says "Google made this key; it does not expire". The plan vectors are regenerated; they are not Swift-copied. *(2026-12-04, M3b.8: built as `plan.IdentityRouteFact`, which names the writer's route as config names it, and the writer's alone, since a plan's consent is to the writer; the reader's route reaches the documents at M3b.12 (a reading of the design's D7, departure). `withIdentityRoute` puts it after the command's own facts and before the trailing notices in every plan of the 13 commands that is not blocked; fact types went from 19 to 20. The `google_made_key` line reads "the writer: google_made_key, the installer's key in credentials.yaml (fallback 3); Google made this key; it does not expire", the certificate route's "the writer: certificate, this machine's writer certificate". The 16 plan vectors were regenerated once, each of the 15 plans gaining the fact and a new digest; no Swift file changed.)*
- **Texts.** *(2026-12-02, M3b.7: left by M3b.7, recorded and not changed, on a record whose writer this machine does not open: the writer workflows' remedies "run 'farcast kernel deploy'" (kernel meter, kernel confirm, build's and run's kernel check, and world's, costs' and usage's kernel_absent and their prose), "run 'farcast connect' first" (kernel deploy, storage deploy, redeploy, toolchain, connect --status, build, run, world's tunnel sections, usage's network half and the keyholder commands), the registry refusals' "run the command interactively or with --yes" and `msgNoRegistryRecorded`, connect's "run 'farcast redeploy'", "'farcast release' and reinstall", "run 'farcast storage deploy'" (storage state, unseal and key pin), the lost-keeper and rotation remedies naming storage key pin and rekey, and the pin notes. Such a record is made only by a fixture or a hand edit until M3b.14. M3b.8 to M3b.11 rewrite these paths as their commands come to work on the certificate route: this step for those that call the cluster alone, M3b.9 to M3b.11 for those that also call Google. Also left, and older than M3b.7: "instance %q records no cluster endpoint; 'farcast install' records one", though `install` refuses an existing name.)* *(2026-12-04, M3b.8: of these it keyed on the writer's route those that name `storage key pin` or `storage key rotate` as a step: the pin's and the rotation's remedies, keeper revoke's report line, storage state's pin notes, and unseal's and the hand-over's clauses, each unchanged on `google_made_key` and the certificate route. Those naming commands that also call Google (kernel deploy, connect, storage deploy, redeploy, release, rekey, the registry break-glass, keeper's rotate-with-rekey) stay unkeyed, for M3b.9 to M3b.11.)* *(2026-12-06, M3b.9: `msgNoRegistryRecorded` is gone, a record that names no registry being planned with one to be created; the break-glass refusal's "… interactively or with --yes" (`msgPlanNeedsShrike`) stands, for a recorded registry whose read fails, and is not keyed on the route. The no-registry refusals of `build`, `run` and `toolchain` now end in `registryRemedy`: on a connected instance "run 'farcast redeploy %s', 'farcast kernel deploy %s' or 'farcast storage deploy %s', which creates it after its consent", and otherwise "run 'farcast connect %s' first". It is not keyed on the route: no certificate-route record exists before M3b.14, by which time M3b.11 has opened those deploys there. The other remedies naming commands that also call Google stay unkeyed, for M3b.10 and M3b.11.)*
  - `writerRefused` names "the instance's writer service account". *(2026-12-04, M3b.8: built: "the cluster refused instance %q's writer service account (RBAC)" and "the cluster's endpoint refused instance %q's writer service account (IAM)"; `preflightUID`'s text says "as its writer".)*
  - `loadInstallerKey`'s text (:193) is reworded for fallback 3. *(2026-12-02, M3b.7: reworded already, as "instance %q's record names a Google-made key for its writer, and credentials.yaml holds none (a blank key, Application Default Credentials), which farcast does not use", reached only with the writer on `google_made_key`; it names no command and claims nothing of what was sent, since it is reached after a plan's reads.)* *(2026-12-04, M3b.8: `loadInstallerKey` is again one loader, for the writer on fallback 3 and for every Google call made through `loadGoogleKey`, in one kind, `credential_missing`, and one text per cause, none of which says anything of what was sent: the missing, the unreadable and the unparsable file's texts dropped "; nothing was sent" (§4). `release` and the package-level `ensureRegistry` that `toolchain` uses still read `credentials.yaml` directly, unchanged.)* *(2026-12-06, M3b.9: no longer of `toolchain`: the package-level `ensureRegistry` is gone, and `toolchain` reads the key only as its writer, after its consent, through `loadInstallerKey`. `release` still reads it directly, until M3b.10, and `loadInstallerKey` now also serves the plan's role source.)*
  - A device that holds no writer role gets `credential_missing` with the remedy `device add <instance> --role writer` (§11, gap 13). *(2026-12-02, M3b.7: at M3b.7 a record that names no writer route is refused "instance %q's record names no writer on this machine", `credential_missing`, naming no command; the certificate route's writer is refused before any store is opened, so a device without the writer role is not met yet.)* *(2026-12-04, M3b.8: built: the refusal quoted in the note before this one now ends "; 'farcast device add %s --role writer' adds it, from M3b.16", and the refusal of such a record's Google calls carries that remedy in parentheses (departure). Where the record names the certificate route and this machine's identity store lacks the writer's keys, the same remedy follows "this machine holds no keys for the role", found before a question by `writerReadyHere`'s stat (`RoleState`), which opens no key, or when the writer opens. Each is `credential_missing`; `device add` itself is M3b.16's.)*
- **Custody.** `custodyCallers` lists the `OpenForWrite` and `GiveConsent` sites. *(2026-12-04, M3b.8: built: `custodyCallers` names `writerConsent` as the one `GiveConsent` site and `certificateWriterCredential` as the one `OpenForWrite` site, both in `cli/identity.go`; `custodyImporters` is unchanged, and devicekey's product code changed in comments only.)*

**Owns.** *(2026-12-04, M3b.8: tested against the fakes, offline, under a network guard. Twelve read-only review rounds, each finding verified refute-first, and twelve fix rounds ran. The build's 109 overlay mutants each failed their tests, and a final sweep of 51 single-replacement mutants over the consent and ordering invariants was all killed; two mutants were left surviving, a coverage edge no test row builds and one masked by an outer re-wording ([the design's §20](adr-0024-design.md#20-amendments-from-m3b8s-build-2026-12-02-to-2026-12-04)).)*
- R7: a writer key opened under any purpose but a consented write, a renewal or an enrolment. *(2026-12-04, M3b.8: tested by `TestWriterNeverOpensBeforeConsent` and the custody scan's `custodyCallers`.)*
- R6: a reader leaf renewed with the writer anchor key, or a writer leaf renewed outside a consented command. *(2026-12-04, M3b.8: tested by `TestAWritersDueLeafIsRenewedOnlyAfterConsent`.)*

The tests: *(2026-12-04, M3b.8: built, among 67 Test functions in 17 new test files; the named ones are in `m3b8d_test.go`, beside `TestAnInteractiveYesOpensTheWriterAfterItsQuestion`, which runs the certificate writer end to end for the commands that call the cluster alone, and `TestN1ReadsBeforeTheQuestionOrSaysItDidNot`. M3b.7's pins of "opens from M3b.8" were flipped.)*
- `TestWriterNeverOpensBeforeConsent`: each of the 13 writing commands, interactive with a "no", leaves no writer purpose in the log and no writer exchange. *(2026-12-02, M3b.7: the identity seam, `identityOpener(dir, role, purpose)`, is handed each store open's role and purpose (read, plan, verify, write or state), which a test's replacement logs with the store's calls; at M3b.7 only the reader's are asked for.)* *(2026-12-04, M3b.8: built over all 13 commands, a "no" at the first question on fallback 3; on the certificate route the seven that call only the cluster answered "no" and the six that also call Google were refused in `googleAPIRefused`'s words before any question, with nothing opened; and the six whose plan reads the cluster also on the summary path: no writer identity call, exchange, impersonation, installer-key open or write; `credentials.yaml` unread where no D5 read precedes the question; and each run with no terminal refused before anything opens.)* *(2026-12-06, M3b.9: it now expects `googlePlanRefused`'s words, M3b.11's text, for those six.)*
- `TestYesIsWriterConsent`. *(2026-12-04, M3b.8: built: on fallback 3 each command that takes `--yes` opens the writer with `ConsentYes`; on the certificate route `kernel meter`, `kernel confirm`, `storage key pin` and `storage key rotate` open the writer's keys once, with `ConsentYes`, as the federated writer alone, and the six that call Google are refused in `googleAPIRefused`'s words with nothing opened; `reader grant`, `git-credential set` and `rm` and `--grant-bucket` refuse `--yes` with nothing opened or read.)* *(2026-12-06, M3b.9: in `googlePlanRefused`'s words since M3b.9.)*
- `TestConfirmOpensTheWriterAfterTheComparison`. *(2026-12-04, M3b.8: built: a stale digest is refused `plan_changed` with nothing of the writer opened; a matching one opens it with `ConsentConfirmed`, after any reader's reads, and a `farcast-system` replaced as the writer opens is refused by its uid comparison, with nothing written.)*
- A writer leaf due for renewal renews only after consent. *(2026-12-04, M3b.8: built as `TestAWritersDueLeafIsRenewedOnlyAfterConsent`: answered no, `kernel meter` leaves `identity/writer/` byte for byte as it was; answered yes, only the writer's leaf and its key change there.)*
- The reader leaf's renewal never opens `writer/`. *(2026-12-02, M3b.7: R5's tests hold `identity/writer/` at mode 000 through every read command and plan on the certificate route, against the fakes.)* *(2026-12-04, M3b.8: the same test holds `identity/writer/` at mode 000 while `ps` and `storage key pin --plan` renew the reader's leaf and succeed.)*

**Delivers.** *(2026-12-04, M3b.8: delivered offline and not walked; §6's rows say how.)*
- "Custody at every command" (S3c).
- The `clusterref.go:159`/`:193` clause (S8c).
- The fallbacks' plan fact (S10d).

**Size.** About 650 product lines and 1,300 test lines, across 12 command files. *(2026-12-04, M3b.8: about 3,206 product lines added and 883 removed in 30 files: 24 cli files, `config/instance.go`, `plan/facts.go`, and comments in devicekey's `custody.go` and `doc.go` and kube's `client.go` and `doc.go`; about 7,900 new test lines in 17 files, with 67 Test functions, and 1,297 lines added and 506 removed in 41 tracked test files; the 16 plan vectors, one line each. No other testdata, no Swift file, and no vendor, `go.mod` or exec-allowlist change. The gates passed: `go vet` with and without the integration, walk and realapi tags, golangci-lint with no issue, every affected package with `-race` under a network guard, and `./check.sh` on the dev Mac on 2026-12-04.)*

**Risks.**
- The interactive UX changes on an instance whose reader is not yet granted. *(2026-12-04, M3b.8: so it did: an interactive run whose plan reads the cluster, on a reader route whose reader is not granted, is refused before anything is opened, naming the remedy and, where a `--yes` run would get past, `--yes`, storage key rotate excepted; an instance with no reader route takes the summary path.)*
- Under a Q24 "no", scripts need `--plan` and `--confirm`. *(2026-12-04, M3b.8: Q24 was answered yes, so `--yes` is the writer's consent. `kernel meter` and `kernel confirm`, which asked nothing, now refuse a run with neither a terminal nor an answer, so a scheduled `kernel confirm` passes `--yes`.)*

### M3b.9: planck and the registry through role tokens; registry writes after consent

**Changes.** *(2026-12-02, M3b.7: of the writer workflows' remedies M3b.7 left (M3b.8's Texts), M3b.9 to M3b.11 rewrite those of the commands that also call Google, as each comes to work on the certificate route.)* *(2026-12-04, M3b.8: what this step takes from M3b.8: on the certificate route the writer opens for the cluster after consent, but every command that also calls Google is still refused there in `googleAPIRefused`'s words before anything of the writer opens: kernel deploy, storage deploy and build in every run but `--plan` and `--confirm`, whose plans meet the refusal at their Google reads after reading the cluster as the reader; `run` in every run but `--plan`, before anything is opened or fetched; connect's first deploy and resume and redeploy in every run but `--plan` and `--confirm`, whose plans meet it at their registry reads; and `toolchain`, before it resolves a tag. The remedies naming those commands (kernel deploy, connect, storage deploy, redeploy, the registry break-glass) stay unkeyed, and `openRole` still returns the `kube.Credential` alone.)* *(2026-12-06, M3b.9: built 2026-12-05 to 2026-12-06 on M3b.8, and not walked: nothing ran against Google, a cluster or Cloud Shell, and every test is offline, against fakes under a network guard. planck is opened with a role's token source everywhere in cli but `install` and `release`: the plan's D5 reads planck makes with one provider, and the ensure, its pull grant and the pushes with another, the writer's, opened only after the command's consent. No command ensures a registry before its consent, a record that names no registry is planned, by a first `connect` or a resume, `redeploy`, `kernel deploy` and `storage deploy`, with one to be created (`build`, `run` and `toolchain` still refuse it), a reconnect makes no Google call, and `toolchain` asks in a terminal or takes `--yes`. Both §7 rows due before this step were settled by the operator on 2026-12-05, at their defaults. On the certificate route `toolchain` runs as the federated writer after its consent, while the deploy commands and `build` stay refused there until M3b.11, and storage, secrets and `release` until M3b.10. Certificate-route records are made only by test fixtures until M3b.14, so what an operator meets is on the records `install` writes: the ensure after consent, the plans of a record that names no registry, the reconnect, `toolchain`'s question, an installer key whose email has another shape refused at the registry step [inf: a billed dead end until M3b.14], the registry token's mint, which outside `install` and `release` ignores the environment's proxy and names `farcast` as its user agent, and several texts. Of what it took from M3b.8 it rewrote the no-registry remedy of `toolchain`, `build` and `run` and removed `msgNoRegistryRecorded`'s, the break-glass refusal's staying; the other remedies naming those commands stay unkeyed, and `openRole` still returns the `kube.Credential` alone. Its departures from this section are listed in [the design's §22](adr-0024-design.md#22-amendments-from-m3b9s-build-2026-12-05-to-2026-12-06).)*
- **New file `cli/googlecreds.go`: `roleTokens(dir, meta, role, consent, consumer)`,** for every route: *(2026-12-02, M3b.7: `openRole` returns the `kube.Credential` alone, not the `kube.RoleTokens` the M3b.7 section named: that return comes with this step, which first needs Google token sources (departure). The certificate route's reader credential is built once per role per identity store per process (`roleCredentials`).)* *(2026-12-06, M3b.9: built as role sources, not as `roleTokens`: a `roleSource` of one of two kinds, `sourcePlan` for the D5 reads planck makes (the bucket's labels and IAM policy, which `storage deploy`'s plan reads, stay on `loadGoogleKey` until M3b.10) and `sourceWriter` for planck's writes and the pushes, made by `planSource(dir, meta)` and `writerSource(dir, meta, consent)`, both with `kube.ScopesRegistry` (N9). It holds the record, its kind, the writer's consent and the scopes, no key material, and prints its kind alone. Its refusals are made where it is made, before any opener: `sourcePlan`'s route (`googlePlanRefused`) and a check of the installer's key (`loadInstallerKey`), `sourceWriter`'s route alone (`googleWriterRefused`); its tokens are built only in `defaultProviderOpener`. It is built for the writer and the plan's fallback reads only: the reader's, the federated reader and `reader.key`'s 2LO, come with M3b.11, whose D5 reads are the reader's, and `openRole` keeps returning the `kube.Credential`, which `sourceWriter` wraps (departures).)*
  - federated, on the certificate route; *(2026-12-06, M3b.9: for the writer alone: `sourceWriter` resolves through `openRole` with the command's consent, which on this route opens the federated writer (`OpenForWrite` after consent), then `kube.TokenSourceFor`; each provider impersonates once, and nothing new is cached. `sourcePlan` is refused on this route, in M3b.11's words.)*
  - kube's 2LO over `reader.key` or `credentials.yaml`, on the fallbacks. *(2026-11-27, M3b.3: `TokenSourceFor`'s key route takes only `GenerateAccessTokenPath`'s email shape; this step confirms it ([the design's §14](adr-0024-design.md#14-amendments-from-m3b3s-build-2026-11-27), departure 5).)* *(2026-12-06, M3b.9: over `credentials.yaml` alone, on `google_made_key`, for both kinds: `sourcePlan` reads it through `loadInstallerKey` as `loadGoogleKey` did, uncounted by `installerKeyRead`, and `sourceWriter` through `openRole`'s `installerKeyCredential`; each then `kube.ParseServiceAccountJSON` and `kube.TokenSourceFor`. The email shape is confirmed: a `credentials.yaml` whose account has another email shape, which `install` accepts, still opens the writer for the cluster but is refused for registry calls, `credential_missing`, quoting no email, so such an instance's first connect is refused at its registry step after `install` has created a billed cluster [inf], until M3b.14's install (`TestM3b9cAnInstallerKeyOfAnotherShapeWritesTheClusterAndNotTheRegistry`). The registry token is now minted by kube, whose token client ignores the environment's proxy, where the vendored library's client honoured it; planck's Artifact Registry and Resource Manager calls and the OCI push still honour it (departure).)*

  The CLI never hands planck an empty credential or SA JSON. A go/ast scan checks that every `planck.Open` in cli passes `Tokens`. planck's SA-JSON loaders stay for the harness only, a small departure from D6's sentence, recorded. *(2026-12-06, M3b.9: built as `TestEveryPlanckOpenHandsATokenSource`, over the shipped non-test files under `farsight/cli/`, with a self-test of 28 planted sources (`TestThePlanckOpenScanSeesEveryForm`): each `planck.Open` must take a `planck.Config` literal with `Tokens:` and no `Credentials:`, but for two expiring exceptions, `install.go` until M3b.14 and `release.go` until M3b.10, each of which must still break the rule. So the SA-JSON loaders stay for `install`, `release` and the harness until those steps, not for the harness only, and not for fallbacks 2 and 3 as D6 says (departure).)*
- **`providerOpener` (fatline.go:160)** becomes `(meta, roleSource)`. *(2026-12-06, M3b.9: built so, as `func(meta *config.InstanceMetadata, src roleSource) (planck.Provider, error)`, with `openProviderDefault` the package seam tests replace.)*
  - `defaultProviderOpener` builds `planck.Config{Tokens}`. *(2026-12-06, M3b.9: built so: it resolves the source's tokens, then opens planck with the record's project and region and `Tokens`, never `Credentials`, so a refused source never reaches planck.)*
  - toolchain's opener (toolchain_cmd.go:75-77) moves to the refusing seam. *(2026-12-06, M3b.9: built so: its default is `openProviderDefault`, and its builder's a new package variable, `mirrorBuilderDefault`; `TestUnsetSeamsRefuseInTests` refuses both in tests.)*
  - Commands that plan and then realize open two providers, because of the lazy caches (gke.go:57-60). *(2026-12-06, M3b.9: built so. The plan's provider (`planSource`) makes every D5 read planck makes: in `planRegistry`, whose provider also reads storage deploy's project number, and in `readPushGrant`, for build and run. The writer's (`writerSource`) is opened only after consent: in the deployer's ensure (`fatlineDeployer.ensureRegistry`), reached from `realizeRegistry`, which takes the writer's consent explicitly, and in `toolchain`'s last step. Every ensure and push uses the writer's; of the planned access only its fields are read after consent. Storage deploy's read of the bucket's labels and IAM policy, and its `--grant-bucket` write, are not planck calls, and stay on the installer's key until M3b.10.)*
- **`registryAccess` splits.** *(2026-12-06, M3b.9: built as a third state beside a recorded registry and nil, which still means FatLine alone: a registry to be created, with no prefix and no lookups, its images planned under the registry's location and the instance's name (departure).)*
  - `planRegistry` keeps the writer route's token on the fallback routes until M3b.11, and refuses on the certificate route (§4). *(2026-12-02, M3b.7: it refuses there already, through `loadGoogleKey`'s `googleAPIRefused`, before `credentials.yaml` is read: "instance %q's Google API calls on the certificate route are not made before M3b.9; the installer's key was not read", which this step replaces with §4's M3b.9 texts.)* *(2026-12-06, M3b.9: built so, through the plan's role source: the installer's key on `google_made_key`, and on the certificate route M3b.11's words (§4's M3b.9 row), whether or not the record names a registry. On a record that names none it looks nothing up and plans a registry to be created: `create_repository` and `set_pull_grant` at the registry's location and name, a named image kept as named, a carried one pushed, `--source` or a farcast that carries nothing built, and a notice, said before every question, that the registry is created after the yes. A new plan vector, `connect_first_unregistered.json`, shows it; every other vector is unchanged.)*
  - `realizeRegistry` runs as the writer, after consent. *(2026-12-06, M3b.9: built so, with the consent the command's writer was opened with: after `--confirm`'s comparison, a terminal's yes or under `--yes`. An ensure's answer whose name or location is not the one asked for, or whose prefix is not an image path a push can name, is refused before it is recorded, `internal`; a recorded registry whose prefix moved is refused as before, and an ensure that fails stops the command with nothing pushed or deployed. On a plan with a registry to be created the decisions are rebased onto the prefix the ensure answered, and one whose image is not under the planned registry is refused before anything is pushed. A first connect stopped there keeps the mTLS material it minted, which the next connect reuses, as with a recorded registry since M2.6.)*
- **No Google write before consent.** *(2026-12-06, M3b.9: built for the registry: no command ensures it, grants its pull or pushes to it before its consent, in any mode, which `TestNoGoogleWriteBeforeConsent` holds over a recording planck fake.)*
  - `registryForPlan` and `deployRegistry` (:642-646, :704-707) stop ensuring before the plan. The plan states `create_repository`, and the ensure runs after consent. *(2026-12-04, M3b.8: until this step a registry the record does not name is still ensured before the question, a Google write minted from `credentials.yaml` before consent: by connect and redeploy in a terminal (`registryForPlan`, which since M3b.8 ensures only under `--yes` or in a terminal) and on the granted paths of kernel deploy and storage deploy. On their summary paths it is ensured after the yes, and a run with no terminal and no `--yes` ensures nothing.)* *(2026-12-06, M3b.9: built so: `registryForPlan` never ensures, `deployRegistry` is gone, and kernel deploy and storage deploy call `planRegistry`, their plans losing the `ensure` parameter; so the M3b.8 note's departure is ended, and under `--yes` the registry is ensured once, at realize. The break-glass that deploys FatLine alone now covers only a recorded registry whose plan-time read fails: on a record that names none, a failed read is refused, and a failed ensure after consent stops the command with nothing deployed. On such a record storage deploy's ensure comes after its bucket and keyring mint, the keyholder's ServiceAccount and any bucket grant, which a failed ensure leaves in place and its refusal names, and a repository adopted at the ensure is pushed over with no foreign-tag check (departures).)*
  - connect's reconnect ensure (connect.go:499-510) is skipped. A missing repository is reported, and the next deploy re-ensures it after consent. *(2026-12-06, M3b.9: built at the operator's decision of 2026-12-05, a departure from ADR 0007 decision 1: a reconnect opens no writer, reads no Google or writer key, opens no provider and makes no Google call, in any mode, and its plan binds no registry facts, only the writer's route and, on a record that names no registry, a notice. What it reports is that record's lack, from the record alone: "Instance %q's record names no image registry, and a reconnect creates none: …", naming `redeploy`, `kernel deploy` and `storage deploy`, which create it after their consent. A repository missing at Google behind a recorded registry is not noticed; the next consented deploy's ensure recreates it (departure). Its warning, its "Continuing:" line and `--confirm`'s failure on a failed ensure are gone.)*
  - `toolchain` gains a terminal question and `--yes` (N2). *(2026-12-06, M3b.9: built at N2's default for `toolchain` alone, by the operator's decision of 2026-12-05, but for "never stdin" (its answer is read from stdin when stdin is a terminal, `isTerminal`), in this order: the record and its identity; with no `--builder` and no `--fetcher`, the report, which reads the record alone, writes nothing and asks nothing; a record that names no registry, refused from the record; the writer's route, from the record (`googleWriterRefused`); the anonymous upstream resolve, and its refusal of a tag with the digest it resolves to today; with no terminal and no `--yes`, the usage refusal "'farcast toolchain' needs a terminal to confirm, or --yes", exit 2, before any key is looked at; the writer's key by a stat (`writerKeyHere`, `writerReadyHere`'s third step, factored out, since `toolchain` reaches no cluster); the question, naming each push; and after the yes, or under `--yes`, the writer's provider, the ensure, a moved registry refused before the first mirror, the mirrors and the record. A "no" prints "Aborted.". It has no `--plan` or `--confirm`, and with `--output json` it never asks, so a run with no terminal mirrors only under `--yes`. It creates no registry for a record that names none; its ensure recreates the recorded repository and its pull grant if they are missing at Google. On the certificate route it runs as the federated writer after consent, shown in tests only.)*
  - The package-level `ensureRegistry` (fatline.go:551-557) goes. *(2026-12-02, M3b.7: M3b.7 gave it `googleAPIRefused`, so toolchain's registry ensure refuses every writer route but `google_made_key` before the key is read; reconnect's ensure is the deployer's, which refuses through `loadGoogleKey`.)* *(2026-12-06, M3b.9: gone, with `toolchain`'s own "load credentials for %q" refusal: `toolchain` builds `writerSource` and calls `ensureRegistryAs`. A blank or unparsable `credentials.yaml` passes its stat and is refused when the writer opens, after the yes or under `--yes`, `credential_missing`, in `loadInstallerKey`'s words, with nothing mirrored and the record unchanged.)*
- **`fatline.go:168` moves.** *(2026-12-06, M3b.9: moved: `defaultProviderOpener` hands planck the role's tokens, and fatline.go reads no `ServiceAccountKey`.)*

**Delivers.** S8d (`fatline.go:168`). *(2026-12-06, M3b.9: delivered offline and not walked; §6's row says how.)*

**Tests.** *(2026-12-06, M3b.9: built, among 51 Test functions in 8 new test files. Seven read-only review rounds, each finding verified refute-first, and seven fix rounds ran: the first round found two product defects, both in operator texts, and every later round only test gaps, stale comments or nits. A final sweep rebuilt every product mutant of the build, the fix rounds and the reviews, 278 in all, against the final tree: 275 killed, 2 equivalent and 1 whose anchor is gone, none surviving ([the design's §22](adr-0024-design.md#22-amendments-from-m3b9s-build-2026-12-05-to-2026-12-06)).)*
- `TestNoGoogleWriteBeforeConsent`: a recording planck fake; an interactive "no" makes no `EnsureRegistry`. *(2026-12-06, M3b.9: built over connect's first deploy and resume, redeploy, kernel deploy and storage deploy on their paths, the reconnect in every mode, and `toolchain`, on a record that names a registry and on one that names none, each provider recording the kind of source it was opened with: before consent no writer's provider opens and nothing is ensured, pushed or built, and the reconnect opens no provider. From fix rounds 3 to 5 it also runs each command's questions declined one at a time, the last included, `run` among them, in 140 rows: 98 that decline one question and 42 that answer every question yes.)*
- `toolchain` without a terminal or `--yes` is refused. *(2026-12-06, M3b.9: built as `TestM3b9cToolchainNeedsATerminalOrYes`: a usage error, exit 2, in either output mode, with nothing opened, not even the identity store for the writer's state, and nothing changed. Beside it, in `m3b9c_toolchain_test.go`: the report and the tag refusal with neither, a "no", the writes after consent, the federated writer on the certificate route, a missing key refused before the question and an unusable one after the yes, no cluster endpoint or CA needed, a moved registry, and a record that names none or another instance.)*
- The opener fakes in about 31 files: a mechanical change. *(2026-12-06, M3b.9: mechanical, in 14 existing test files; `m3b2config_test.go`'s went with its test and subtest of the package-level `ensureRegistry`, whose successors are in `m3b9c_toolchain_test.go`. The tests that pinned the ensure before the question, the reconnect's ensure, the unregistered refusals and `toolchain`'s run without a question were flipped.)*

**Size.** About 550 product lines and 1,100 test lines. *(2026-12-06, M3b.9: 1,294 product lines added and 619 removed in 21 files: 16 cli files, the new `googlecreds.go` among them, `storage/storage.go`'s certificate-route text, and comments in config's `instance.go`, kube's `doc.go`, planck's `registry.go` and the gke adapter's `registry.go`; 5,495 new test lines in 8 files, with 51 Test functions, and 710 lines added and 753 removed in 34 tracked test files; one new plan vector and no other testdata. No Swift file, and no vendor, `go.mod` or exec-allowlist change; `check.sh` changed in a comment, its estimate of the cli package's test time. The gates passed: gofmt on the changed files, `go vet` with and without the integration, walk and realapi tags, golangci-lint with no issue, the cli package and those beside it with `-race` under a network guard, and `./check.sh` on the dev Mac on 2026-12-06.)*

**Risks.** Test churn. *(2026-12-06, M3b.9: so it was: 710 lines added and 753 removed in 34 tracked test files beside the new ones. Two things it leaves are recorded: kube's token mint ignores the environment's proxy while planck's calls and the OCI push honour it, so an operator whose only egress is a proxy would meet it at the mint [inf]; and the key route's email shape, a billed dead end [inf] until M3b.14's install. The cli package's tests now take 833 to 945 s alone.)*

### M3b.10: storage, secrets and `release` through role tokens

**Changes.** *(2026-12-02, M3b.7: with M3b.9 and M3b.11, this step rewrites the writer workflows' remedies M3b.7 left for the commands that also call Google (M3b.8's Texts).)* *(2026-12-04, M3b.8: what this step takes from M3b.8: `release`, the storage object commands and the secret commands are refused on the certificate route before `credentials.yaml` is read, as at M3b.7, and M3b.8 changed none of `release.go`, `storage.go` and `secret.go`; the remedies naming `release`, `storage key rekey` and keeper's rotate-with-rekey stay unkeyed.)* *(2026-12-06, M3b.9: what this step takes from M3b.9: the certificate route's text for storage, secrets and `release`, "instance %q's Google API calls for storage, secrets and release on the certificate route are not made before M3b.10; the installer's key was not read", from `googleAPIRefused` (`storageRefused`, the bucket grant's open and `release`) and, after "instance %q's ", from `storage.Open`'s `ErrCertificateRoute`; `loadGoogleKey`, whose one caller left is storage deploy's bucket grant open, serving both its plan's read of the bucket's labels and IAM policy and its `--grant-bucket` write, neither a planck call; `release`'s `planck.Open` with the installer's key, one of the go/ast scan's two exceptions, until this step; the "load credentials for %q" texts of `release` and `storage.Open`; and the key loads of `mintStorage`, through `storage.Open`, and of the storage commands. There is no `roleTokens` for this section's scan to name: on `google_made_key` the role sources read `credentials.yaml` in `sourcePlan`, through `loadInstallerKey`, and in `sourceWriter`, through `openRole`'s `installerKeyCredential`. `toolchain`'s remedy is done (`registryRemedy`), not keyed on the route.)*
- **storage.**
  - `storage.Options` gains an explicit role.
  - `storage.Open` (storage.go:83-134) stops reading `credentials.yaml`. *(2026-12-02, M3b.7: since M3b.7 it reads it only for a writer on `google_made_key`: the certificate route is refused with `storage.ErrCertificateRoute`, whose words are cli's word for word, and every other writer route, a record naming no writer and one with no identity with `storage.ErrWriterRoute`, both `credential_missing` in cli; the cli refuses such a record first, in `storageRefused`, through `checkRecordIdentity` and `googleAPIRefused`.)*
  - `OpenBucketGrants` takes a token source, and `openBucketGrantsDefault` the role.
  - GCS gets `ScopesStorage`.
- **Writes after consent.**
  - `storage cp`'s upload, after a question or `--yes` (N2).
  - `secret set`, after a question read from the controlling terminal, never stdin, or `--yes`, or `--from-file`.
  - `storage rm` and `secret rm` list first (pinned until M3b.11), then open the writer after their question: two sessions.
- **`release`, whole.** *(2026-12-02, M3b.7: `release` refuses a record that names no identity route and a writer on any route but `google_made_key` before `credentials.yaml` is read, `checkRecordIdentity` then `googleAPIRefused`; on the certificate route its calls come as the writer from this step.)*
  - `LoadInstanceCredentials` goes.
  - The gate stays pinned until M3b.11.
  - planck and storage open as the writer after the retype (`ConsentAnswered`) or `--yes` (`ConsentYes`).
  - `releaseReaderOf` stays, for an `uploaded_key` reader only. *(2026-12-02, M3b.7: it already says a certificate-route reader in its own words, never as M2's two Cloud Shell lines, until M3b.13's block.)*
- **The call sites move:** `release.go:143`, `storage/storage.go:98`, and `storagedeploy.go:140` through `storage.go:238`. *(2026-12-02, M3b.7: they are now at release.go:153, storage/storage.go:128, storagedeploy.go:141 and storage/storage.go:269.)*
- **A scan:** only `roleTokens`' fallback-3 branch reads `credentials.yaml`.

**Delivers.** S8e.

**Tests.**
- `secret set`'s question never reads stdin.
- The writer in `rm` opens only after the question.
- `release`'s writer opens only after the retype.

**Size.** About 550 product lines and 1,100 test lines.

**Risks.** GCS scope handling in the role token source.

### M3b.11: D5, the reader's resource-scoped reads (Q9)

**Goal.** No plan or read command presents a writer token. The project number comes from the record. *(2026-12-02, M3b.7: until then, under `--plan` and `--confirm`, the plans read the cluster as the reader, on the certificate route the federated reader, and make their installer-key Google reads (the registry's, the project number's and the IAM policies') only for a writer on `google_made_key`; on every other writer route they refuse them, having read the cluster, and the help texts say so ([the design's §19](adr-0024-design.md#19-amendments-from-m3b7s-build-2026-12-01-to-2026-12-02)).)* *(2026-12-04, M3b.8: still so for kernel deploy, storage deploy and build, and for connect's and redeploy's registry reads; `run`'s deploy plan is no longer computed on such a record, since `run` is refused before anything is opened in every run but `--plan`. On `google_made_key` an interactive run makes these reads with the installer's key before its question where a granted reader read the plan, and after the yes on the summary path.)* *(2026-12-06, M3b.9: what this step takes from M3b.9: the plan's role source, `sourcePlan`, which makes the D5 reads planck makes (the registry's lookups, the project's number, the repository's IAM policy) with the installer's key on `google_made_key`, and on the certificate route refuses them, "instance %q's Google API reads in a plan on the certificate route are made as the reader from M3b.11; the installer's key was not read" (`googlePlanRefused`), whether or not the record names a registry; the same refusal at the top of `Run` of connect's first deploy and resume, redeploy, kernel deploy, storage deploy and build in every run but `--plan` and `--confirm`, and of `run` in every run but `--plan`, and in `yesGetsPast`; the reader's role sources, the federated reader and `reader.key`'s 2LO, which M3b.9 did not build; and `registryRemedy` and the reconnect's notice, which name deploys refused on the certificate route until this step.)*

**Changes.** *(2026-12-02, M3b.7: with M3b.9 and M3b.10, this step rewrites the writer workflows' remedies M3b.7 left for the commands that also call Google (M3b.8's Texts).)* *(2026-12-06, M3b.9: `toolchain`'s is done: its remedy for a record that names no registry, `registryRemedy`, which `build`'s and `run`'s share, names the deploys that create the registry and is not keyed on the route, since no certificate-route record exists before M3b.14, by which time this step has opened those deploys there.)*
- **The recorded number.**
  - `readPushGrant` (buildgrant.go:143-195) and `readBucketGrant` (storagedeploy.go:1140-1202) take `Identity.ProjectNumber`, parsed to an `int64` > 0.
  - `GrantReader.ProjectNumber` leaves the plans.
  - Its "never recorded" contract (planck/registry.go:126-128) is amended:
    - on the certificate route, every exchange's audience embeds the number, so a successful exchange proves it [inf];
    - on the fallbacks, `install` reads it once as the writer (M3b.14).
  - A record with no number makes the plan print the existing `PROJNUM=` line.
- **The grant writers.**
  - planck gains `RegistryRoleGranter`, which reuses `getPolicy`, `setPolicy` and `grantRole` (registry.go:452-476). It is never inside `EnsureRegistry`, which runs under `--yes`.
  - gcs gains a member-grant variant, because `checkGrantArgs` (gcs/iam.go:212-231) refuses an empty shared principal.
- **Plan facts,** each never covered by `--yes`:
  - `set_reader_repository_grant`, in `connect`;
  - `set_reader_bucket_grant`, in `storage deploy`, after `mintStorage`, in the same consented run.

  The first plan before its grant states its lookups as "not yet readable by the reader". They are then made after the grant, as the writer, under the same consent (DES:1198's default).
- **Reads as the reader:** *(2026-12-02, M3b.7: on the certificate route `storage ls`, `storage usage`, `storage cp` and `secret ls` refuse at M3b.7, before `credentials.yaml` is read, in cli's `storageRefused` or `storage.Open`'s `ErrCertificateRoute`.)*
  - `planRegistry`, `RegistryGrant`, and the bucket's `Validate` and `GrantState`;
  - `storage ls`, `storage usage` and `storage cp`'s downloads;
  - `secret ls`;
  - `release`'s gate (N11): as the reader when one is granted; otherwise after the retype, as the writer, before any delete. The "scope shown first" order is lost only there, and the gate line says so.
- **Roles (N3):**
  - `roles/artifactregistry.reader` on the repository;
  - `roles/storage.objectViewer` and `roles/storage.legacyBucketReader` on the bucket.

  Both are [unverified] as the smallest. A policy read the reader cannot make reads `GrantUnknown`, which plans already state.

**Owns.** R9: one of the installer-minted reads presenting a writer token. `TestInstallerMintedReadsPresentTheReader` has one subtest per read in D5's list, and the planck and gcs fakes record the token's role.

**Delivers.** S9.

**Tests.**
- `TestReaderGrantsNeverUnderYes`.
- The first-deploy plan vector.
- `release`'s gate on both paths.

**Size.** About 500 product lines and 1,000 test lines.

**Risks.**
- Role sufficiency, settled at the walk.
- The reader now reaches ciphertext and plaintext images (Q9's trade).

### M3b.12: documents, warnings, kinds, the rehearsal and the line vectors; Swift lockstep

**Changes (Go).**
- **`instances`.**
  - Each entry gains `identity: {routes: {reader, writer}, roles, anchor: ok|expiring|expired}`, from the record's `AnchorNotAfter` and `Roles()`, which only stat. No ID, number, pool, provider or role ID appears in it. *(2026-11-26, M3b.1: `anchor` from `AnchorWarnsAt` and `AnchorExpiredAt` on the record's `AnchorNotAfter`.)* *(2026-12-02, M3b.7: cli's identity-store interface holds `RoleState` and `OpenForRead` alone, so `Roles` joins it here; the reader's state already comes from the store's open and `RoleState`, stat-only.)* *(2026-12-04, M3b.8: it also holds `OpenForWrite`, which opens the writer's keys only after consent. The plans' `identity_route` fact names the writer's route alone, so the reader's route reaches the documents here, a reading of the design's D7.)*
  - A top-level `pending: [{name, kind, state, since, stale}]`, stale after 7 days by the `now` seam. An errored entry is reduced to its name and error.
  - The human table gains a pending section, and "No instances on this machine" (:203) is fixed.
  - The leak check (cmdvectors_test.go:88-92) covers the new pseudonyms.
- **`world`.** *(2026-12-02, M3b.7: carried here. `scrubMessage` replaces the identity values case-sensitively, and a composition of a principal's forms, a JSON-escaped principal then percent-encoded, keeps its subject. A Kubernetes RBAC 403 keeps the API server's own message, which names `User "<email>"`, so on the certificate route the reader account's email reaches the errors of `ps`, `logs`, `costs`, `usage` and `reader grant`; world's document scrubs it.)* *(2026-12-04, M3b.8: and the writer's (C2): on the certificate route a Kubernetes 403's own message names the writer account's email, and `writerRefused` wraps it, so it reaches the errors of the 13 writing commands beside the reader's; only `world`'s document scrubs account emails. Carried here.)*
  - `worldInstance.identity`.
  - A sixth section, `identity` (N6), with its own kind and a deadline under the 60 s ceiling. It lists providers as the reader (`IAMReader`) and reports `{read, known, unknown}`.
  - New alerts: `anchor_expiring` (45 days), `anchor_expired`, `unknown_provider`, and one for the fallback route. Each takes subject `instance` or `operator`. An unknown provider is never a device.
- **The router** (cli.go `run`, after `config.Load` :160-169) warns on stderr only, with a clock seam, about:
  - a pending install older than 7 days;
  - an anchor within 45 days of its end, or past it, from the records alone, never reading `writer/` files.

  A record that fails to load gives no warning.
- **Kinds.** `credential_expired` (N4) replaces M3b.7's interim mapping. It moves `errorKinds` (kinds.go:47-54), the README kinds list and `testdata/kinds/kinds.json`. *(2026-12-01, M3b.6: this step also decides, in its Swift lockstep, whether a refused pasted line and a read-back that does not match what this device made get a kind of their own, or stay `internal`, as both are today, as is `verifyEnrolment`'s refusal of its own input; `internal` there is the kind for anything else, which need not be a farcast bug. M3b.6 added no kind: `kube.ErrIAMRefused` maps to existing ones row by row.)* *(2026-12-02, M3b.7: that interim mapping is a cli sentinel, `errCredentialRefused`, which `identityStoreRefused` gives for `devicekey.ErrAnchorExpired` and `clusterKind` kinds `credential_refused`, in a row after the cluster's; `credential_expired` is its own kind from here. M3b.7 added no kind.)*
- **Schema 3** (N5), in `worldSchema`.
- **The line vectors.** `testdata/coordinates/` joins check.sh:397's list. *(2026-12-01, M3b.6: the directory holds one file, `lines.json`: the tags, the absent field, 120 parse entries and 16 check entries. `./check.sh` does not copy it yet; this step adds it to the copy.)*
- **The rehearsal** moves to the certificate route (N12): `kubetest.Federation.Start`, the IAM API fake, an identity-store fixture and an `Identity` record. *(2026-11-27, M3b.3: built as `kubetest.StartFederation`, which has no address option and no recording-off mode, and whose leaf names the IPv4 loopback address alone; a restarted rehearsal and a long-lived log need both ([the design's §14](adr-0024-design.md#14-amendments-from-m3b3s-build-2026-11-27)).)* *(2026-12-02, M3b.7: until then its record names the reader on `uploaded_key` and the writer on `google_made_key`, and a rehearsal made before M3b.7 is refused.)*
- **README.** "What each read tells the provider" gains `world`'s identity section, and states that `instances` opens no key.

**Changes (Swift, same step).**
- `CLIDocuments.schema` = 3.
- `WireListing.pending`, `CLIListing` and a `PendingInstall` model. `CLIReader`'s allowed set excludes pending names.
- `WireListingEntry.identity` and `InstanceListing`, with word tables.
- `WireInstance.identity`.
- The sixth `Section` case, the `WireSections` field and the mapping list (CLIDocuments.swift:426-438).
- `WorldAlert.Kind`, `alertKind`, and the kind table (:90-114).
- `ProblemText.remedy` rewritten for `device add`, `device renew` and `reader grant`. *(2026-12-02, M3b.7: Swift did not move at M3b.7. `ProblemText` offers the reader-setup steps for `credential_missing` on any section, and from M3b.7 that kind also comes on the network and seal sections and on the instance entry for a record whose identity is refused, where `reader init` and `reader record` refuse; this rewrite meets it. Settings' reader-state steps meet the same gap: for `key_missing` they name `farcast reader init --rotate`, which refuses a reader on the certificate route, and for `not_granted` `farcast reader grant`, which stops at the writer's M3b.8 refusal where the writer is on the certificate route too.)* *(2026-12-04, M3b.8: `reader grant` no longer stops there: on the certificate route it applies its RBAC as the federated writer after consent, or, on a machine holding no writer keys, refuses before its question with the `device add` remedy, "from M3b.16".)*
- A minimal line parser and its test, over the copied coordinates vectors (N8). *(2026-12-01, M3b.6: the vectors give each refusal as the line, field and reason codes of `LineError`'s closed sets (three kinds of line, 13 fields, 7 reasons), never English, so the Swift parser mirrors those sets; every refusal a parser or a check gives is a vector, held so by the test, so a Swift parser that skips a check fails one. The 16 check entries are `CheckSetupLine`'s and `CheckDeviceLine`'s, with their `want`.)*
- The vectors, copied byte for byte.

**Owns.**
- R18a: a pending install not listed by `instances`, or listed without its state or age.
- R18b: a warning before 7 days, or none after (tested at 6 d 23 h and at 7 d).

**Delivers.**
- S12;
- S2a (listing) and S2b (warning);
- S4d (`world` marks unknown providers).

**Tests.**
- `TestInstancesOpensNoKey`: the purpose log holds `Open` and `Roles` only, with a FIFO `leaf.key` (nosecrets_test.go:129/:173 technique). *(2026-12-02, M3b.7: `instances` already tells the reader's state by the store's open and `RoleState` alone, never `OpenForRead`, and M3b.7's tests hold it so through the identity seam's log.)*
- `TestInstancesReadsOnlyTheRecords` allows `pending.yaml`.
- R5's table gains `world`'s identity section. *(2026-12-02, M3b.7: R5's tests are three functions M3b.7 added beside the existing ones: `TestWorldNeverOpensAWriterCredentialOnTheCertificateRoute`, `TestReadCommandsPresentOnlyTheReaderTokenOnTheCertificateRoute` and `TestPlansOpenOnlyTheReaderKeys`.)*
- New vectors:
  - `instances/pending.json`, `instances/certificate.json`;
  - `world/certificate_route.json`, `anchor_expiring.json`, `unknown_provider.json`, `fallback_route.json`, `identity_unreadable.json`.

**Size.** About 800 Go lines, 450 Swift lines and 900 test lines.

**Risks.**
- Breaking the lockstep.
- Every Refresh now adds STS, IAM Credentials and IAM API calls, which is new provider visibility.

### M3b.13: `release`'s teardown block

**Changes (release.go).**
- **Before the confirmation:** `setupblock.Release` is rendered from `CheckedIdentity`, and is route-aware. On fallback-3 records made before M3b.14, no IAM teardown is printed, as at 4bbbb5f. *(2026-12-01, M3b.5: `Release` takes the record's provider IDs beside the `Instance`, and with an empty `Pool` renders no pool lines ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departures 5 and 6).)* *(2026-12-02, M3b.7: until then `release` reports a reader on the certificate route, in human and JSON form, as "instance %q's reader on the certificate route, with its account, its pool and its providers, stays in Google; release prints their teardown from M3b.13", naming no ID and no email, which this block replaces. `release` refuses a writer on any route but `google_made_key` first, so the line is met only beside such a writer, on a record a fixture or a hand edit makes.)*
- **The gate line** says the writer keeps its project roles, and its provider stays trusted, until the block is pasted.
- **The block** is printed after `DeleteCluster`, with the node SA after the cluster. JSON gains `teardown {block, sha256}`.
- **The keys:** `identity/` is erased with `Store.Erase` before `RemoveInstance`.
- **Failure:** a failed `DeleteCluster` keeps status `deleting`, so a rerun reprints the block.
- **"No such instance"** (:101-107) names `install --name X --abandon` when a pending entry exists.
- **New: a crashed install** (§11, gap 9). A record in status `provisioning` whose cluster never existed (install crashed after `AdoptPending`) releases cleanly: absent objects are skipped, the block is printed, and the record is removed.

**Delivers.** S5b, `release`'s teardown block.

**Tests.**
- `TestReleaseRendersBeforeRemove`.
- `TestReleaseWriterAfterRetype`.
- `TestReleaseProvisioningWithoutCluster`.
- R16's `Release` shape, wired: the printed block equals the generator's. *(2026-12-01, M3b.5: the block, once its question is answered y, has four endings: complete, not complete, the project number's stop and the IAM API's stop. `release` reads none of them back, so which it was is the human's to see ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departure 15).)*

**Size.** About 300 product lines and 600 test lines.

**Risks.** The block is the only copy once the record is removed (pitfall 14). JSON carries it, for the app to keep.

### M3b.14: `install` from the paste; fallback 3; pending, resume and abandon; the node account required (X2 decided)

**Changes.**
- **planck (in this commit).**
  - An empty `NodeServiceAccount` is refused in `planCreate` and `planEnsureRegistry`.
  - `nodeServiceAccountFmt` and `nodeServiceAccountMember` are deleted.
  - `grantPull` makes no `projects.get`.
  - The registry tests move: registry_test.go :137-185, :206-227, :490-495, :1161-1196 and :1198-1230; registry_integration_test.go:130-131.
  - The fixtures move: install_test.go:164, writecommands_test.go:3172, config/instance_test.go:89.
  - In cli, `registrySpec` and `recordRegistry` (connect.go:846-884) record `Puller` as the node account.
- **`install`, in D7's order** (pitfall 10.1): *(2026-12-02, M3b.7: until this step `install` writes the writer as `google_made_key` and the reader as `none`, and certificate-route records are made only by test fixtures (`setTestRoutes`), against which M3b.7's opener, gates and remedies are tested. From here such records are made from the paste and become real, and the certificate route's refusals M3b.7 wrote naming this step, a reader "not recorded on this machine; this machine's enrolment records it (from M3b.14)" and key_missing's "from M3b.14 and M3b.16", are what its enrolment answers.)* *(2026-12-04, M3b.8: the certificate route's writer, which M3b.8 opens after consent through `OpenForWrite`, is likewise tested only on fixtures until this step makes real records.)*
  1. `validateInstanceName`, then refuse a name already recorded (`InstanceExists`) or pending (`PendingExists`, naming `--coordinates` and `--abandon`). Both are local reads, made before any key. :115-121 moves ahead of :100-112.
  2. Draw the pool, the two provider IDs, the three SA IDs and the condition title. Persist `pending.yaml` (kind `install`, state `keys_made`) before showing anything.
  3. `devicekey.Enrol(rand.Reader, PendingIdentityDir, [Reader, Writer], now)`.
  4. Show the anchor PEMs, `setupblock.Setup` and its SHA-256, and the console guide. Mark `setup_shown`. `--setup-only` exits here. In JSON mode it prints `{anchors, block, sha256, guide}`. *(2026-12-01, M3b.5: `ConsoleGuide` returns `Guide{Steps, Block}`, not a bare `Block` ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departure 1).)*
  5. Take the setup line at the prompt, or through `--coordinates`, which is the only way in JSON mode. Mark `coordinates_received`. *(2026-12-01, M3b.5: the console guide's last step asks the human for the project's number, not the setup line (D7's console route); this step names only the line ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departure 2).)* *(2026-12-01, M3b.6: at the prompt and through `--coordinates` alike, the line is checked by `CheckSetupLine` with `want` from the pending draw, which holds the project to `--project` and every ID to the drawn one and gives the number as the one new value; a refusal names the field and the reason, never the line. The console route's bare number has no parser in M3b.6: it is this step's ([the design's §18](adr-0024-design.md#18-amendments-from-m3b6s-build-2026-12-01)).)*
  6. `verifyEnrolment` for both roles, with the in-memory identities, or `OpenForEnrolment` when resumed. *(2026-11-26, M3b.1: the pending state records "verified" before `EnrolmentVerified`, and a resume that meets `ErrNotEnrolling` has nothing left to verify.)* *(2026-12-01, M3b.6: `verifyEnrolment` returns only an error, and does not call `EnrolmentVerified`. So `install`, which then opens planck as the reader (step 7) and later as the writer (step 10), exchanges once more per role in the process, unless this step changes the signature to hand the verified credentials on: that is accepted, or changed here.)*
  7. `planck.Open` with the reader's tokens, then `Validate`, as the reader [inf: `clusterViewer` carries `container.clusters.list`].
  8. `warnIfBelowFloor`, then consent by y/N (`ConsentAnswered`) or `--yes` (`ConsentYes`).
  9. `AdoptPending`, which puts the record, `Identity` and the keys in place before any cluster call. A resume that finds both a record and a pending entry runs `ResumeAdoption`. *(2026-11-26, M3b.2: `AdoptPending` refuses an entry not at `verified` while it holds keys or a certificate route. So step 6 ends by saving `verified` and then calling `EnrolmentVerified` for each role, before step 9 hands off; a resume that finds `verified` calls `EnrolmentVerified` again first.)*
  10. `planck.Open` with the writer's tokens, then `CreateCluster` with `NodeServiceAccount`, the registry with the node account as puller, and the health check. *(2026-12-06, M3b.9: what this step takes from M3b.9: `install.go`'s entry in `planckOpenAllowed`, the go/ast scan's exceptions, which `TestEveryPlanckOpenHandsATokenSource` says to remove once `install` hands planck tokens, at steps 7 and 10; `install`'s own registry ensure, the one ensure that records the registry it is answered with no `answeredAsAsked` check, unlike every ensure made through `ensureRegistryAs` [inf: that this step's rework of `install` is where that changes]; the pull grant, which names the project's default compute account until this step's node account, `registrySpec` naming none; and the email-shape dead end, an installer key of another email shape that `install` accepts and the registry step refuses, which goes with `--credentials` [inf] ([the design's §22](adr-0024-design.md#22-amendments-from-m3b9s-build-2026-12-05-to-2026-12-06)).)*
- **`--abandon`.**
  - It acts on a pending entry of kind `install` only, and refuses when a record exists.
  - It prints `setupblock.Abandon` from `pending.yaml`'s IDs, with its SHA-256, and JSON `teardown`. *(2026-12-01, M3b.5: `Abandon` takes an empty `Pool` with an empty `Device` for a route with no pool, and has, once its question is answered y, the four endings, which this step meets as M3b.13 does for `release`: where the project's list of enabled APIs is read and lacks the IAM API, as where the setup never ran in a project that had not enabled it, or stopped at that first API, it ends on the IAM API's stop line and completes only once that API is enabled ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departures 6 and 15).)*
  - It erases the pending keys (`Store.Erase`), then the entry. *(2026-11-26, M3b.2: first `PendingOnly`, then the erasure, then `RemovePending`, which also removes an instance directory that a stopped hand-off left with no record.)*
- **Fallback 3, `--google-made-key <file>`** (Q16's specifics):
  - the `GoogleMadeKey` block and console steps;
  - a terminal question only, "Google made this key; it does not expire". It is never under `--yes`, and refused when not interactive; *(2026-12-04, M3b.8: M3b.8 reads Q24's "`--yes` never selects fallback 3" as this choice of route: a `--yes` run that opens a writer the record already names on `google_made_key` widens nothing, as `devicekey/custody.go`'s comment says.)*
  - the key's `client_email` must equal the drawn writer SA (§11, gap 8);
  - the number comes from the line, and is checked by one `projects.get` as the writer after the question (D2's install read); *(2026-12-01, M3b.5: the `GoogleMadeKey` block prints the setup line with `-` for the pool and both providers, after its done line and before its console steps, and only when nothing was refused; the number comes from that line ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departures 3 and 4).)* *(2026-12-01, M3b.6: that line is checked by `CheckSetupLine` against a `want` with the pool and both providers "", even where `install` drew a pool. It is not the last thing `GoogleMadeKey` prints: its console steps follow the line ([the design's §18](adr-0024-design.md#18-amendments-from-m3b6s-build-2026-12-01)).)*
  - the routes: writer `google_made_key`; reader `none` until `reader init` (N14). *(2026-12-02, M3b.7: M2's `install` writes these routes from M3b.7, and `reader init` and `reader record` set the reader to `uploaded_key`.)*
- **Removed:** `--credentials`, `readCredentials`, `msgCredentialsRequired` and `msgCredentialsEmpty`.
- **`installResult`** gains `identity_route` and `roles`.
- **Custody:** `install.go`'s importer, and its `Enrol` and `OpenForEnrolment` sites, are listed.
- **X2:** enforced as decided (§7). *(2026-11-26, M3b.2: the spike answered yes on the dev Mac; a shipped check would cost a raw system call Apple does not support [inf] and FarCast's first `unsafe` import outside a test ([the design's §13](adr-0024-design.md#13-amendments-from-m3b2s-build-2026-11-26)).)*

**Owns.**
- R19: an install that makes a key, or shows a block, for a recorded or pending name (an `Enrol` seam proves no key is made); or that calls `CreateCluster` before the record holds the keys and the coordinates. A fake planck checks both crash windows.
- R18c: `--abandon` printing other than exactly the setup's teardown, leaving a pending key, refusing a pending install, or acting on a finished record.

**Delivers.**
- S1;
- S2c (abandon);
- S5a (random IDs, a pool and three SAs per instance);
- S7b (`grantPull` and the metadata name the node account; the default compute account is gone);
- S10a (fallback 3).

**Tests.**
- `TestInstallFromThePaste`:
  1. `gcloudtest` runs the shown block.
  2. Its state feeds the federation fakes.
  3. The line is typed at the prompt.
  4. The planck fake asserts `Validate` with the reader's token, and `CreateCluster` with the writer's token and the node account.
- Resume through `--coordinates` in a new process. *(2026-12-01, M3b.6: the new process checks the line with `CheckSetupLine` against the `want` from `pending.yaml`'s draw.)*
- `TestInstallSetupOnlyIsReproducible`: one digest across processes.
- `TestInstallRefusesAForeignLine`.
- `TestGoogleMadeKeyNeverUnderYes`.
- `TestGoogleMadeKeyMustNameTheDrawnWriter`.
- The R15 regression: an empty node account is refused.

**Size.** About 950 product lines and 1,700 test lines (`install_test.go` rewritten).

**Risks.**
- `Validate` as the reader is [inf].
- Autopilot and the node account are [inf].
- Settle timing.
- The pause and the paste are new to the operator.

### M3b.15: `device coordinates`, `ls`, `known` and `rm`

**Changes (`cli/device.go`).**
- **`coordinates`** prints the device-coordinates line from the record. *(2026-12-01, M3b.6: it renders `DeviceCoordinates.Line()`, the `c1` line, the cluster's name included, from the record. `Line()` refuses an empty pool, as on a fallback-3 record, as `ErrInput`, so this step checks for a pool first. A rehearsal's record has the region `rehearsal-local`, which the region's shape refuses, so `device coordinates` cannot render a rehearsal's record unless the rehearsal gets a region-shaped name or keeps coordinates out of it.)*
- **`ls`** runs `ListProviders` as the reader, then `ParseProviders`. Each provider is labelled own (from the record's `Roles`), known (`Identity.Known`) or unknown, with `DELETED` handled. *(2026-11-26, M3b.1: `ParseProviders(list, number, pool)`; providers are labelled by provider ID only, never by `RoleID`.)*
- **`known <instance> <line>`** runs `ParseDeviceLine`, then `UpdateInstanceMetadata`, merged per key. *(2026-12-01, M3b.6: it calls `CheckDeviceLine(line, pool)` with the record's pool, not the bare parser, so another instance's device line is refused; the line's roles are positional, the reader's provider first ([the design's §18](adr-0024-design.md#18-amendments-from-m3b6s-build-2026-12-01)).)*
- **`rm <instance> <provider>…`, or `--role writer`:**
  - The role ID comes from this machine's anchor for its own providers, or from `RoleIDFromCondition` on a reader read for others. *(2026-11-26, M3b.1: from `ParseProvider`'s `RoleID`, which reads the mapping and the condition, never from `RoleIDFromCondition` alone.)*
  - It prints `setupblock.DeviceRm` with its digest. *(2026-12-01, M3b.5: `DeviceRm` takes `Provider{ID, RoleID}` values, and its block, once its question is answered y, has the four endings; `device rm` reads none back, so a revocation's `Teardown complete.` is the human's to see ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departures 5 and 15).)*
  - After a y/N or `--yes`, it erases only this machine's own roles (`RemoveRole`; the reader is refused while the writer stays). *(2026-11-26, M3b.1: `RemoveRole` runs under one per-instance lock, which M3b.16's `AddRole(Writer)` takes too: without it, a `RemoveRole(Reader)` racing another process's `AddRole(Writer)` can leave a writer alone, and M3b.2's config has no such lock.)*
  - It warns before revoking the last writer-capable device this machine knows of.

**Owns.** R17: `device rm` printing, for a provider this machine did not make, a binding removal not taken from that provider's condition, or erasing this machine's keys for a provider it did not make.

**Delivers.** S4a: `coordinates`, `ls`, `known` and `rm`, removing the writer role included.

**Tests.**
- The `ls` labels.
- R16's `DeviceRm` shape, wired.

**Size.** About 450 product lines and 750 test lines.

**Risks.** The reader cannot see another principal's binding on an SA (stated in D4).

### M3b.16: `device add` and `device renew`

**Changes.**
- **`device add <instance> --role reader|writer`** (reader by default, Q8). *(2026-12-04, M3b.8: M3b.8's refusals already name it as the remedy for a machine with no writer, "'farcast device add %s --role writer' adds it, from M3b.16". Until this step, on a certificate-route record whose machine holds no writer keys, the reader flow's remedies still name `reader grant` and `kernel meter`, since `writerOpensHere` reads the record only, and those then refuse before their question with that remedy (`writerReadyHere`).)*
  - **On a device holding the reader:** `AddRole(Writer)`, then `AddWriterRole`'s block, then Enter, then `verifyEnrolment` for the writer. That includes the writer provider's read-back. *(2026-11-26, M3b.1: `AddRole(Writer)` runs under `rm`'s per-instance lock (M3b.15), and the verification is followed by `EnrolmentVerified(Writer)`.)* *(2026-12-01, M3b.5: `AddWriterRole`'s block, like `AddDevice`'s, stops, having changed nothing, where the IAM API is not enabled, or the pool is absent, DELETED or not read ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departures 15 and 16).)* *(2026-12-01, M3b.6: `verifyEnrolment` takes the reader from `OpenForRead` and the writer from `AddRole`; the reader's verification, its read-back included, runs again so that the writer's read-back has the reader's credential.)*
  - **On a new machine (N7):**
    1. Take the device-coordinates line. *(2026-12-01, M3b.6: `ParseDeviceCoordinates` reads the `c1` line, whose last field is the cluster's name, so the record takes its cluster from the line, whatever this machine names the instance.)*
    2. Make a pending entry of kind `device_add`, then `Enrol` into it.
    3. Show `AddDevice`'s block, then wait for Enter, then verify.
    4. Create the record through `AdoptPending`: *(2026-11-26, M3b.2: with the status `running`, which `AdoptPending` requires of a `device_add` entry, and only once the entry is at `verified` and `EnrolmentVerified` has run, as for an install ([the design's §13](adr-0024-design.md#13-amendments-from-m3b2s-build-2026-11-26), departure 1).)*
       - the region comes from the line;
       - the endpoint from `planck.Open` as the reader;
       - the cost limit from the kernel's in-cluster record, read as the reader, or "unknown";
       - no FatLine PKI and no keyring are transferred, and the command says so.
  - **`device add <instance> --abandon`** prints `AbandonDeviceAdd`, this device's providers only, never the pool or the SAs, and erases the pending keys (§11, gap 7). `install --abandon` refuses a `device_add` entry. *(2026-12-01, M3b.5: after an addition that stopped on the IAM API's line, `AbandonDeviceAdd` stops on its own line, `iamOffDevice`, which says that addition changed nothing, and completes once that API is enabled ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departure 15).)*
  - It ends by printing the device line. *(2026-12-01, M3b.6: `DeviceLine.Line()`: the `d1` line, the pool, then the reader's and the writer's provider IDs, `-` for the writer on a reader-only device, which `device known` holds to its record's pool.)*
- **`device renew`.**
  1. Per role: `RenewAnchor`, then `Renew`'s block, then Enter.
  2. `OpenStaged`: the writer's under the command's y/N or `--yes`.
  3. Exchange and impersonate under the settle rule. *(2026-12-01, M3b.6: through `verifyEnrolment`, with the staged anchors' identities from `OpenStaged`, so step 4's read-back is its `CheckNamedProvider` against the staged anchor.)*
  4. The read-back: the provider's trust store must now hold the new anchor alone (§11, gap 6).
  5. `CommitAnchor`, then the record's `AnchorNotAfter`.

  It resumes from `StagedCertificates`. `--discard` is allowed only while the current leaf still exchanges (walkm3a_test.go `stepRenewDiscard`). *(2026-11-26, M3b.1: a resume that meets `ErrRenewalInterrupted` runs `CommitAnchor`, then reads `CurrentCertificates` for the record's `AnchorNotAfter`.)*
- **Custody:** the `AddRole`, `RenewAnchor`, `OpenStaged`, `CommitAnchor`, `Enrol` and `OpenForEnrolment` sites are listed.

**Owns.** R8: a role ID derived from a key, a name or a counter, or changed by an anchor renewal.
- Renewal keeps the role ID and the record's provider.
- devicekey's derivation mutants are re-run.

**Delivers.** S4b (`add` with the writer role, and `renew`). That completes §7's device bullet, and "the read-back in every enrolment" (S4c).

**Tests.**
- Add end to end through `gcloudtest` and the federation fakes: reader-only, then the writer added and removed.
- Commit only after a successful exchange.
- Discard refused when the current leaf no longer exchanges.
- The R6 and R7 regressions for renewal. *(2026-12-04, M3b.8: for commands, M3b.8 tests them offline, by `TestAWritersDueLeafIsRenewedOnlyAfterConsent`, `TestWriterNeverOpensBeforeConsent` and the custody scan's `custodyCallers`; this step adds `device renew`'s.)*

**Size.** About 800 product lines and 1,300 test lines.

**Risks.**
- A staged leaf can expire before commit (pitfall 7); the default is to stage again.
- A new machine's record lacks FatLine and the keyring.

### M3b.17: fallback 2 for both roles

**Changes.**
- **`install --uploaded-key`** (Q16): *(2026-12-02, M3b.7: until this step a writer on `uploaded_key` is refused by `openRole`, "instance %q's writer on the uploaded-key route opens from M3b.17", its Google API calls by `googleAPIRefused`, "instance %q's Google API calls on the uploaded-key route are not made before M3b.17; the installer's key was not read", and by `storage.Open`'s `ErrWriterRoute`, and the reader flow's remedies append " from M3b.17, when the writer on the uploaded-key route opens" (`writerStep`); this step replaces them.)*
  - RSA-2048 per role (`kube.NewReaderKey`);
  - `setupblock`'s upload variant: `InstancePart` plus the two uploads, with no pool and no providers;
  - the line back carries the number and the two key IDs; *(2026-12-01, M3b.5: `InstancePart` is built as a block of its own that ends on its done line and, only when nothing was refused, the setup line, `s1` with `-` for the pool and both providers and no key ID; this variant either composes the part's lines and prints its own line, or the setup line's format changes in `setupblock` and M3b.6's parser both ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departure 4).)* *(2026-12-01, M3b.6: the line formats now also live in `LineError`'s closed sets and in `cli/testdata/coordinates/lines.json`, which Swift copies at M3b.12; so a key-ID field or a new line kind in that file moves Swift a second time, and this variant either keeps the key IDs out of it or that is accepted here ([the design's §18](adr-0024-design.md#18-amendments-from-m3b6s-build-2026-12-01)).)*
  - the number is checked by one `projects.get` as the writer, after install's question.
- **`reader init` and `reader record`** become fallback 2: *(2026-12-02, M3b.7: they set the reader's route to `uploaded_key` already, and refuse, before they write anything, a reader on any route but none and `uploaded_key`, `credential_missing`. The two refusals of :404 and :409 are now at readerinit.go:489 and :494.)*
  - they adopt D3's random names, with no display name;
  - readerinit.go:404 and :409 are reworded to name the policy and the routes still open. *(2026-12-02, M3b.7: they are now readerinit.go:489 and :494.)*
- Fallback 2's `device add` stays out of scope, and is stated.

**Delivers.** S10b: fallback 2, `reader init` and `record`, and the reworded messages.

**Tests.** The R20 and R13 regressions for the variant, and the `identity_route` lines.

**Size.** About 1.5 d.

**Risks.** It cannot be walked in the operator's organization, where upload is blocked.

### M3b.18: fallback 1, OIDC with one single-key JWKS per role (separable)

**Changes.**
- **kube:** an `STSHost` constant (sts.googleapis.com), and an ES256 JWT subject-token exchange through the leaf's `crypto.Signer`. It sends no client certificate.
- **devicekey:** a role key's JWKS. It is ported from `m3aES256JWT` and `m3aJWKS`, with V5's mapping and condition.
- **`setupblock`:** the `createOIDC` variant, with the JWKS in a here-document. The console route takes the JWKS as a file the CLI writes.
- **Routes:** `public_key`. *(2026-12-02, M3b.7: until this step `openRole` refuses both roles on this route, "instance %q's writer on the public-key route opens from M3b.18" and "instance %q's reader on the public-key route opens from M3b.18; nothing was sent", which the reader's state, `reader grant` and `meteredReaderNote` also give; `googleAPIRefused` refuses its Google API calls, "instance %q's Google API calls on the public-key route are not made before M3b.18; the installer's key was not read"; and the reader flow's remedies append " from M3b.18, when the writer on the public-key route opens" (`writerStep`). This step replaces them.)*

**Delivers.** S10c.

**Tests.** The R1-R4 and R10 regressions for the plain STS host. The JWT never formats. *(2026-11-27, M3b.3: R10 stays open on one path outside M3b.3's plan: the cluster API path's `unreachable` keeps Go's error words whole, which for an answer Go cannot parse are the server's own bytes; a separate fix, or this step ([the design's §14](adr-0024-design.md#14-amendments-from-m3b3s-build-2026-11-27)).)* *(2026-11-27, after M3b.3: that path is fixed, by a separate fix the same day: `unreachable` keeps only Go's own network words, a server's TLS alert in the alert shape, or "no readable answer" ([the design's §15](adr-0024-design.md#15-after-m3b3-the-cluster-apis-errors-2026-11-27)). The registry client has the same flaw, and is not fixed.)*

**Size.** About 1.5 d. If the operator defers it, a dated note in ADR 0024 says so.

### M3b.19: the records sweep and the walk runbook

- `docs/runbooks/adr-0024-m3b-walk.md`, written and not run.
- The README sweep.
- The design's "Amendments from M3b's build".
- Dated notes (§8).
- About 1 d.

**Review rounds,** as M3a's: security, correctness and tests reviews after M3b.8, after M3b.14 and after M3b.16. Each finding is checked against the code, then overlay mutants run per area, under the sandbox profile. *(2026-12-04, M3b.8: the first ran after M3b.8: twelve read-only rounds and twelve fix rounds, with overlay mutants ([the design's §20](adr-0024-design.md#20-amendments-from-m3b8s-build-2026-12-02-to-2026-12-04)).)* *(2026-12-06, M3b.9: rounds ran after M3b.9's build too, beyond this list: seven read-only rounds and seven fix rounds, with overlay mutants and a final sweep that rebuilt every product mutant ([the design's §22](adr-0024-design.md#22-amendments-from-m3b9s-build-2026-12-05-to-2026-12-06)).)*

---

## 6. Coverage

Each item has exactly one owner, the step that delivers it. "Built on" and "kept green by" are prerequisites and regressions, not delivery. §7's multi-part bullets are split into their clauses, and R18 into its three semicolon-separated rows.

### §7 bullets

| §7 bullet (clause) | Owner | Built on | Kept green by |
|---|---|---|---|
| S1 Certificate route for installer, writer and reader; `install --name` with no `--credentials`; keys, show, paste, line back, verify, install; the pending directory makes it resumable | M3b.14 | M3b.1-M3b.13 | — |
| S2a Pending installs listed by `instances` with state and age | M3b.12 | M3b.2 | M3b.14 |
| S2b A warning from every command after 7 days | M3b.12 | M3b.2 | — |
| S2c `install --abandon` | M3b.14 | M3b.5 (block) | — |
| S3a Two roles per device, each with its own provider | M3b.5 | M3b.1 | M3b.14, M3b.16 *(2026-12-01, M3b.5: delivered offline: each role's provider holds its one anchor, and one provider or one role ID for two roles is refused before anything is rendered)* |
| S3b D2's custody rules in `devicekey` (enrolment purpose, `--yes` kind, `RemoveRole` guard) | M3b.1 | M3a | — |
| S3c Custody kept at every command site | M3b.8 | M3b.7 | M3b.14, M3b.16 *(2026-12-02, M3b.7: built on: one opener for every cluster credential, whose store interface opens the reader's keys alone (`RoleState`, `OpenForRead`) and has no writer opener; `cli/identity.go` is in `custodyImporters` and names none of devicekey's watched functions)* *(2026-12-04, M3b.8: delivered offline: every one of the 13 writing commands opens its writer only after its consent, through `writerConsent`, the one `GiveConsent` site, and `OpenForWrite`, whose one caller is `certificateWriterCredential`, both in `custodyCallers`; tested by `TestWriterNeverOpensBeforeConsent`. The note before this one no longer holds of the writer opener and the watched functions)* |
| S4a `device coordinates`, `ls`, `rm`, `known`; removing the writer role | M3b.15 | M3b.3, M3b.5 | — |
| S4b `device add` (adding the writer role) and `device renew` | M3b.16 | M3b.6 | — *(2026-12-01, M3b.6: built offline what it rests on, `verifyEnrolment`, the settle rule and the `c1` and `d1` lines, wired into no command)* |
| S4c The read-back in every enrolment | M3b.16 (the last enrolment path) | M3b.6 (`verifyEnrolment`); M3b.14 (install's) | — *(2026-12-01, M3b.6: the read-back built offline, `CheckNamedProvider` on each role's provider read as the reader, and shown end to end against the fakes; no enrolment path calls it yet)* |
| S4d `world` marks unknown providers | M3b.12 | M3b.3 | — |
| S5a Random IDs, a pool and three SAs per instance | M3b.14 | M3b.1, M3b.5 | — |
| S5b `release`'s teardown block | M3b.13 | M3b.5 | — |
| S6 The setup-block generator (digest, readerinit-style shell, neutral tags, random condition title, one provider per role, YAML trust stores, node account, two WI counts, writer allowlist with the actAs rule) and the console guide | M3b.5 | M3b.1 | M3b.17, M3b.18 (variants) *(2026-12-01, M3b.5: delivered offline and wired into no command; the console guide covers Setup's route only, and the guides D4 names beside `AddDevice`, `Renew` and `DeviceRm` are not built ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departure 1))* |
| S7a The node account in planck: `buildCluster` names it, and a test checks the create request | M3b.4 | — | M3b.14 |
| S7b `grantPull` and the instance's metadata name it in place of `nodeServiceAccountFmt` | M3b.14 | M3b.4 | — |
| S8a D6: the federated `kube.Credential` | M3b.3 | — | — |
| S8b D6: token providers for planck and datasphere | M3b.4 | — | — |
| S8c `clusterref.go:159` with its check at `:193` | M3b.8 | M3b.7 | — *(2026-12-02, M3b.7: the writer's key is now read by `identity.go`'s `installerKeyCredential`, which `openRole` reaches only for a writer on `google_made_key`, through `clusterref.go`'s `loadInstallerKey`, whose refusal of a blank key, config's `ErrNoServiceAccountKey`, now names no command)* *(2026-12-04, M3b.8: delivered: the writer reads `credentials.yaml` only when it opens on `google_made_key`, after consent, a question being preceded only by a stat of it (`writerReadyHere`); none of `loadInstallerKey`'s refusals says anything of what was sent)* |
| S8d `fatline.go:168` | M3b.9 | M3b.4 | — *(2026-12-06, M3b.9: delivered offline: `defaultProviderOpener` hands planck the role's token source (`planck.Config.Tokens`), never `Credentials`, and `TestEveryPlanckOpenHandsATokenSource` holds every `planck.Open` under `farsight/cli/` to it but `install`'s, until M3b.14, and `release`'s, until M3b.10)* |
| S8e `release.go:143`, `storage/storage.go:98`, `storagedeploy.go:140` through `storage.go:238` | M3b.10 | M3b.4 | — *(2026-12-02, M3b.7: now release.go:153, storage/storage.go:128, storagedeploy.go:141 and storage/storage.go:269)* |
| S9 The installer-minted reads (D5): reader's resource grants as consented acts; `projects.get` replaced by the recorded number | M3b.11 | M3b.9, M3b.10 | — *(2026-12-06, M3b.9: built on: the D5 reads planck makes go through their own role source, `sourcePlan`, on a provider apart from the writer's, with the installer's key on `google_made_key` and refused on the certificate route until M3b.11; storage deploy's read of the bucket's IAM policy stays on `loadGoogleKey` until M3b.10)* |
| S10a Fallback 3 behind its flag and question | M3b.14 | M3b.5 | — |
| S10b Fallback 2; `reader init` and `record` as fallback 2; readerinit.go:404 and :409 reworded | M3b.17 | M3b.14 | — *(2026-12-02, M3b.7: readerinit.go:404 and :409 are now :489 and :494)* |
| S10c Fallback 1, one provider per role | M3b.18 | M3b.14 | — |
| S10d The fallbacks' plan fact `identity_route` | M3b.8 | M3b.2 | — *(2026-12-04, M3b.8: delivered as the writer's route alone, in every plan of the 13 writing commands that is not blocked; the reader's route reaches the documents at M3b.12)* |
| S11 ADC out of the CLI; `GOOGLE_API_CERTIFICATE_CONFIG` unset | M3b.4 | — | M3b.9, M3b.10 *(2026-12-06, M3b.9: kept green for planck: every `planck.Open` in cli but `install`'s and `release`'s takes a role's token source, none `Ambient`; `install` and `release` still pass the installer's key, until M3b.14 and M3b.10)* |
| S12 `instances` and `world` gain route, roles and pending; Swift in lockstep | M3b.12 | M3b.7 | — *(2026-12-02, M3b.7: built on: every record names its routes, and `instances` and `world` refuse one that names none, as an entry's error and in all five sections; no vector and no Swift file changed)* |

### §7 mutation rows

| Row (DES line) | Owner | Kept green by |
|---|---|---|
| R1 A bearer to a host other than IAM Credentials' (:1082) | M3b.3 | M3b.18 |
| R2 The client certificate to a host other than STS's (:1083) | M3b.3 | M3b.18 |
| R3 The environment proxy honoured (:1084) | M3b.3 | M3b.18 |
| R4 A URL taken from input or a file (:1085) | M3b.3 | M3b.18 |
| R5 A read command or plan opening a writer key, exchanging the writer leaf, or impersonating the writer (:1086) | M3b.7 | M3b.12 (`world`'s identity section) *(2026-12-02, M3b.7: tested against the fakes by `TestWorldNeverOpensAWriterCredentialOnTheCertificateRoute`, `TestReadCommandsPresentOnlyTheReaderTokenOnTheCertificateRoute` and `TestPlansOpenOnlyTheReaderKeys`, new functions beside the existing ones)* |
| R6 A reader leaf renewed with the writer anchor key, or a writer leaf renewed outside a consented command or `device renew` (:1087) | M3b.8 | M3b.16 *(2026-12-04, M3b.8: tested offline by `TestAWritersDueLeafIsRenewedOnlyAfterConsent`)* |
| R7 A writer key opened under a purpose other than a consented write, a renewal or an enrolment (:1088) | M3b.8 | M3b.14, M3b.16 *(2026-12-04, M3b.8: tested offline by `TestWriterNeverOpensBeforeConsent` and the custody scan's `custodyCallers`)* |
| R8 A role ID derived from a key, name or counter, or changed by an anchor renewal (:1089) | M3b.16 | — |
| R9 An installer-minted read presenting a writer token (:1090) | M3b.11 | — |
| R10 A response body in an error (:1091) | M3b.3 | M3b.18 |
| R11 A provider accepted by the read-back with another trust anchor or another ID (:1092) | M3b.6 | M3b.14, M3b.16 *(2026-12-01, M3b.6: tested end to end by `TestSetupPasteThenVerify`, a second anchor in the writer's trust store and a condition naming more than the reader's ID, and by `TestVerifyEnrolmentNamesTheFailure`)* |
| R12 Two anchors in one provider, or two IDs in one condition (:1093) | M3b.5 | — *(2026-12-01, M3b.5: tested by `TestTwoAnchorsInOneProviderOrTwoIDsInOneConditionAreRefused`)* |
| R13 A trust-store file that is not Google's YAML with exactly one anchor, its `pemCertificate` the anchor's DER (:1094) | M3b.5 | M3b.17 *(2026-12-01, M3b.5: tested by `TestTrustStoresInBlocksParse`)* |
| R14 A WI count missing a member form, a basic or custom role, or a binding on an SA or the project; or a nonzero count not stopping before any create (:1095) | M3b.5 | — *(2026-12-01, M3b.5: tested by `TestCountsCountWhatD4Counts`; the second count is wider than D4's words, and a policy that cannot be read asks too ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departures 9 and 14))* |
| R15 A cluster create request that does not name the node account (:1096) | M3b.4 | M3b.14 (empty refused) |
| R16 A teardown block (abandon's, release's, `device rm`'s) stopping at an absent object, after every prefix, with `DELETED` left (:1097) | M3b.5 | M3b.13, M3b.14, M3b.15, M3b.16 (wired) *(2026-12-01, M3b.5: tested offline; each wired step meets the four endings of a block whose question is answered y: complete, not complete, the project number's stop and the IAM API's stop ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departure 15))* |
| R17 `device rm`: a binding removal not taken from the foreign provider's condition, or erasing keys for a provider it did not make (:1098) | M3b.15 | — |
| R18a A pending install not listed, or listed without state or age (:1099) | M3b.12 | M3b.14 |
| R18b A warning before 7 days, or none after (:1099) | M3b.12 | — |
| R18c `install --abandon` printing other than the exact teardown, leaving a pending key, refusing a pending install, or acting on a record (:1099) | M3b.14 | — |
| R19 An `install` that makes a key or shows a block for a recorded or pending name; or calls `CreateCluster` before the record holds the keys and coordinates (:1100) | M3b.14 | — |
| R20 A setup block containing `farcast` outside the condition prefix, or the instance's name (:1101) | M3b.5 | M3b.17, M3b.18 *(2026-12-01, M3b.5: tested by `TestBlocksNameNoProductOrInstance`, the console guide included)* |

§7's walk items are in §9.

---

## 7. Operator questions

### Ask before M3b.1

Each of these has a default this plan would build, but either the default is risky or the answer changes a first step's code.

1. **Q24: `--yes` as writer consent on the CLI.**
   - **Default:** yes, as a distinct `ConsentYes`. It never covers what ADR 0023 keeps from `--yes` (`reader grant`, `--embedded`, `run --yes` at the limit), never selects fallback 3, and never applies on the Mac, whose broker keeps `--confirm` alone.
   - **Why it matters:** it decides whether a scripted run opens the writer's anchor and leaf keys with no human. It shapes devicekey's consent kinds (M3b.1) and every writer site (M3b.8), `release --yes`, `install --yes`, and N2's three commands. *(2026-12-04, M3b.8: built so at every writer site: `writerConsent` maps `--yes` to `ConsentYes`, each command's own refusals keep what `--yes` never covers, and `kernel meter` and `kernel confirm` take it as their consent.)* *(2026-12-06, M3b.9: and at `toolchain`'s, the first of N2's three to take it: `--yes` gives `ConsentYes` to the writer that ensures and pushes.)*
   - **If no:** scripts need `--plan` and `--confirm`. Commands that have no plan, `release`, `install`, `toolchain`, `secret set` and `storage cp`, lose scripting.
2. **Q3: IAM's API host as one more bearer host, for the reader's SA token only.**
   - **Default:** yes, by a dated note on D6.
   - **Why it matters:** it widens D6's bearer-host rule, and it adds a provider-visible IAM read to every enrolment, every `device ls` and every `world` refresh. Without it there is no read-back, which is D4's binding check, no `device ls`, and no unknown-provider mark, so D4 reopens. It blocks M3b.3.
3. **X2: where the identity store lives, and whether the ACL limit is enforced.**
   - **Default placement:** `instances/<name>/identity` and `pending/<name>/identity`, both under the 0700 config root.
   - **Default enforcement:** mode bits only, the limit documented, and `ls -led` checked at the walk. A darwin-only check, with stubs for the linux and windows builds, is added only if M3b.2's spike shows that a cgo-free raw `getattrlist` through the already-linked x/sys/unix reports an ACL. That is [unverified]: x/sys has the constant but no wrapper. *(2026-11-26, M3b.2: it does, on the dev Mac. A shipped check would cost a raw system call Apple does not support [inf] and FarCast's first `unsafe` import outside a test; X2's enforcement is decided before M3b.14 ([the design's §13](adr-0024-design.md#13-amendments-from-m3b2s-build-2026-11-26).)*
   - **Why it matters:** M3b places real anchor keys there. An inherited ACL can let another account read a 0600 writer anchor key, which mints project-wide writer tokens for up to 390 days.
   - **When:** the placement blocks M3b.2; the enforcement decision is due before M3b.14.
4. **Q9: the installer-minted reads run as the reader, with resource-scoped grants.**
   - **Default:** yes, with `projects.get` replaced by the recorded number.
   - **Why it matters:** it is the riskiest trade in M3b. A leaked reader token then reaches the instance's ciphertext and its plaintext images: FarCast's own components and the operator's applications. The alternative puts writer tokens into plans, which breaks ADR 0023's broker rule. It is built at M3b.11, but it frames the reader's role in every step before it.

### Can stay at their defaults until the named step

| Question | Default | Settle by |
|---|---|---|
| N1 Interactive plans | As the granted reader. A reader role that is present but not granted refuses, naming `reader grant`. With no reader route at all (fallback 3 alone), a record-only summary that says its reads were not made. Alternatives: strict everywhere; summary everywhere (Plan A); fold the reader's RBAC into `connect`. | before M3b.8 *(2026-12-04, M3b.8: built at its default, for the six commands whose plan reads the cluster; `storage key rotate` asks without the pin where its reader is not granted ([the design's §20](adr-0024-design.md#20-amendments-from-m3b8s-build-2026-12-02-to-2026-12-04)))* |
| N10 `world` may renew the reader leaf | Allowed, and Usage says so | before M3b.7 *(2026-12-02, M3b.7: built at the default: opening the reader may renew its leaf in `identity/reader/` on this machine, which changes nothing in the cloud or the cluster, and `world`'s Usage says so)* |
| N9 Per-consumer impersonation scopes (amends D5.2 for non-cluster consumers) | cluster `TokenScopes`; storage `devstorage.full_control`; registry `cloud-platform` | built at M3b.3; reversing it later is local *(2026-11-27, M3b.3: built, with a fourth set, unexported, for the reader's IAM read ([the design's §14](adr-0024-design.md#14-amendments-from-m3b3s-build-2026-11-27), departure 2))* |
| N2 `storage cp` uploads, `secret set` and `toolchain` gain a question | A terminal question, never stdin, plus `--yes` | before M3b.9 *(2026-12-06, M3b.9: settled by the operator on 2026-12-05, at its default, for `toolchain` alone at M3b.9: a terminal question, or `--yes`; with neither a usage refusal, exit 2; no `--plan` or `--confirm`; its report and its refusal of a tag with that tag's digest need neither. Built so, but for "never stdin": the question reads its answer from stdin when stdin is a character device (`isTerminal`), as every farcast question does; `storage cp` and `secret set` are M3b.10's)* |
| Reconnect's registry ensure | Skipped; the next consented deploy repairs it | before M3b.9 *(2026-12-06, M3b.9: settled by the operator on 2026-12-05, at its default, a departure from ADR 0007 decision 1, and built so: a reconnect makes no Google call in any mode and says, from the record alone, that a record names no registry; the next consented `redeploy`, `kernel deploy` or `storage deploy` creates it, or recreates a repository missing at Google ([the design's §22](adr-0024-design.md#22-amendments-from-m3b9s-build-2026-12-05-to-2026-12-06)))* |
| N3 The reader's resource roles | `artifactregistry.reader`; `storage.objectViewer` with `legacyBucketReader`; unreadable policies read `GrantUnknown` | before M3b.11; settled at the walk |
| N11 `release`'s gate without a reader | After the retype, as the writer, before any delete | before M3b.11 |
| N4, N5, N6 | A `credential_expired` kind; schema 3; a sixth `identity` section reading providers on each refresh | before M3b.12 |
| N8 Line vectors in Swift | Copied, with a minimal Swift parser and test (DES:1196's "with the Swift vectors"). Alternative: Go only until the GUI install. | before M3b.12 *(2026-12-01, M3b.6: the Go vectors are one file, `cli/testdata/coordinates/lines.json`, Go only until M3b.12: refusals as line, field and reason codes, never English, from `LineError`'s closed sets of 13 fields and 7 reasons, which the Swift copy mirrors)* |
| N12 The rehearsal | On the certificate route | before M3b.12 |
| Q16's specifics | `--google-made-key <file>` and `--uploaded-key`; fallback 3 lands with `install` | before M3b.14 |
| N14 A reader under fallback 3 | None unless fallback 2 is open (`reader init`) | before M3b.14 |
| Q13 Neutralising the marks | Opened as its own item; the generator takes the bucket prefix as input. A random bucket prefix would be a planck and datasphere naming step, landed before M3b.14 | before the walk *(2026-12-01, M3b.5: still open; `setupblock` takes the prefix as `Instance.BucketPrefix`, so Q13's answer changes the value it is given, not `setupblock`)* |
| N7 `device add` on a new machine | Records from the line (with the region) and from reader reads; no PKI, no keyring | before M3b.16 *(2026-12-01, M3b.6: the `c1` line also carries the cluster's name, its last field, so the record takes its cluster from the line, whatever the new machine names the instance and whatever Q13 later makes of cluster names; it is a local paste between the operator's machines and reaches no Google object ([the design's §18](adr-0024-design.md#18-amendments-from-m3b6s-build-2026-12-01)))* |
| §9.4's reading | Renewal means an anchor's paste; leaves renew on the device | before M3b.16 |
| Fallback 1 in M3b | Yes, since §7's condition is met | before M3b.18 |
| Q5 Records | Each step's records written last, after `./check.sh`; no cited line moved (D10). Alternative: one records commit at the end (Plan B) | each step |
| Q4, Q6, Q7, Q8, Q11, Q14 | TLS 1.3 for the exchange and 1.2 elsewhere; 390 days; Cloud Shell first, console beside it; added device is a reader; pending listed and warned, never erased by age; `kube.UserAgent` | stay |
| Q12 / V8 | Per-device subject | at the walk |
| Q1, Q2 | Probe-only; no M3b code | — |
| Small build defaults | `--condition-from-file`; the storage API in the enabled set; condition title 30 characters `[a-z][a-z0-9]`; an eight-value setup line; the release block carried in output only | at the walk *(2026-12-01, M3b.5: built so, with the setup line's eight values behind the tag `s1`, and seven APIs in the enabled set ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01), departures 4 and 10))* *(2026-12-01, M3b.6: the setup line parsed as rendered, by `ParseSetupLine` and `CheckSetupLine`; beside it, the `c1` line has nine fields with the cluster's name and the `d1` line four with the pool ([the design's §18](adr-0024-design.md#18-amendments-from-m3b6s-build-2026-12-01)))* |
| The walk's G0 approval | Billable, with a USD 5 cap like M2's | after M3b.19 |

---

## 8. Records each step updates

Each step appends, after `./check.sh` passes, and moves no cited line (D10):
- a dated note in PLAN.md's M3b line;
- a dated note in ADR 0024's Phasing M3b row;
- a dated note in ADR 0023's M3b row;
- "Amendments from M3b.N's build" at the end of the design;
- the sections of `farsight/cli/README.md` it changes:
  - the layout (:226-272, :1732);
  - the documents (:1408-1500);
  - who reads as whom (:1536-1590);
  - the kinds list.

The further records, by step:

| Step | Further records |
|---|---|
| M3b.3 | The design amendments for D5.2's scopes and the audience's narrowing; Q3's dated note on D6 *(2026-11-27, M3b.3: made, with the design's §14)* |
| M3b.4 | planck/README.md:354; datasphere's README (`Ambient`) *(2026-11-30, M3b.4: made, with `farsight/cli/README.md`'s hardening paragraph)* |
| M3b.7 | The README's per-read provider exposure (:1671) |
| M3b.9, M3b.10 | ADR 0007 :32 and :38; the comments at registry.go:588-600; AGENTS.md's ADC and `credentials.yaml` sentences, rewritten in place *(2026-12-06, M3b.9: for M3b.9: ADR 0007's dated notes, at :30, :36 and :74 as well as :32 and :38; AGENTS.md's ADC and `credentials.yaml` sentences, rewritten in place at its :52, to say Application Default Credentials are gone from the CLI and planck is handed a token source, the stored key only in `install` and `release` and, until M3b.10, storage, whose clause is M3b.10's to rewrite; and the gke adapter's comment above `registryCredentials`, now registry.go:604-617, whose last paragraph, :615-617, was added in code to say farcast hands it a role's token source but for `install`, until M3b.14, and `release`, until M3b.10)* |
| M3b.11 | ADR 0019 :95; AGENTS.md's "Still minting the installer's" sentence |
| M3b.12 | `client/apple/README.md` (the vectors) |
| M3b.14 | AGENTS.md's "`install` refuses a missing `--credentials`"; ADR 0007:61 closed; dated notes in phase-1-validation.md:95 (now fallback 3) and phase-3-validation.md:71 (the condition now in the block) |
| M3b.19 | The walk runbook and the sweep |

Commit only when the operator asks.

---

## 9. The billable M3b walk

**Before.**
- M3b.1 to M3b.17 built; M3b.18 optional.
- `./check.sh` green on the walked commit.
- A release `farcast` from `farcast-release`.
- The runbook from M3b.19.
- Q13 answered.
- G0 approval:
  - billable, and hard to reverse, since deleted IDs stay reserved for 30 days;
  - a cap like M2's, USD 5;
  - about USD 1-2 by the floor model [inf];
  - a fresh project in the operator's own organization, where key upload is blocked.

**Setup.**
- The Mac has no gcloud, kubectl, Go or service-account key.
- `GOOGLE_APPLICATION_CREDENTIALS` is set to a decoy path, which must never be read.
- Little Snitch rules are set per host for the release binary: sts.mtls, iamcredentials, iam, container, the DNS endpoint, Artifact Registry and Storage. `oauth2.googleapis.com` must never be contacted, which is the evidence that no 2LO mint ran.
- The operator pastes and types every confirmation. The agent offers console changes in the built-in browser, one explicit yes per change.

**Steps.**
1. Baseline counts. The project's user-managed key count is 0, and stays 0.
2. `install` from the paste.
   - The WI counts read 0 and 0.
   - The line goes back, and verification and the read-back record their settle deltas. *(2026-12-01, M3b.6: `verifyEnrolment` records no settle delta: it drops the settle rule's count of tries and returns only an error, so M3b.14's signature change, or a caller timing it from its mark, must supply what this step records ([the design's §18](adr-0024-design.md#18-amendments-from-m3b6s-build-2026-12-01)).)*
   - No `credentials.yaml` exists afterwards.
   - `ls -led` on `identity/` and `pending/` (X2).
3. Read the cluster's node account back. Autopilot taking it is [inf] until here.
4. `connect`, with the reader's repository grant as a plan fact, then `reader grant`.
5. The reader end to end:
   - `world`, `ps`, `costs`, `usage` and `logs`;
   - the `--plan` and `--confirm` of kernel deploy, storage deploy, build and run.

   This closes A22-7's reader evidence, which M2 left open.
6. `storage deploy`, with the reader's bucket grant, then `storage ls`, `usage`, `cp` download and `secret ls` as the reader.
7. One Artifact Registry and one Cloud Storage Admin Activity entry made through the identity, read back for what `serviceAccountDelegationInfo` names. That decides V8 and Q12.
8. A second device, as a second config home on the Mac (`--config` or `$FARCAST_CONFIG_HOME`):
   - `device add --role reader`, then `device ls` and `device known`;
   - revocation timing with `device rm`.
9. `device renew` on the main device.
10. A second pending install, abandoned, with its block run against a partial setup (free IAM objects).
11. `release`, then the teardown block pasted, then the counts back to the baseline.

**Settles:** *(2026-12-01, M3b.5: and M3b.5's [inf] and [unverified] items: gcloud's `NOT_FOUND` line form; Google's words refusing an iam call while the IAM API is off, and which project's enablement a roles describe naming no project needs; that gcloud with `--quiet` refuses, rather than offering to enable, a disabled API; `--condition-from-file` reading single-quoted YAML scalars with no description; `--all` for a conditional binding; describe of a soft-deleted pool or provider, and whether a providers list names DELETED providers, each handled both ways; a pool's providers going with the pool; `signJwt` and `signBlob` acting as the account; the console labels the guide uses, and whether a display name is required; the storage condition's reach beyond buckets and objects; the flattened-policy format and an empty policy's line; and the blocks under Cloud Shell's shells and awk ([the design's §17](adr-0024-design.md#17-amendments-from-m3b5s-build-2026-11-30-to-2026-12-01)).)* *(2026-12-01, M3b.6: and M3b.6's: the settle rule's 10-minute bound against real propagation, inside which M3a's deltas fit; whether STS answers a provider not yet applied with the `handshake_failure` or `decrypt_error` alert at all, retried if it does [unverified]; whether Google omits an unset display name in a provider's get, since devicekey refuses any `displayName` key [inf]; the region's and the cluster's shapes [inf]; and how far kubetest's fakes model Google: the STS decision by `HoldsFor`, and the IAM API's field order for `displayName`, `description` and `intermediateCas` [inf] ([the design's §18](adr-0024-design.md#18-amendments-from-m3b6s-build-2026-12-01)).)*
- Autopilot and the node account, and its scopes;
- `--condition-from-file`, and removing a conditional binding;
- describe of soft-deleted objects;
- the providers list's shape;
- `Validate` as the reader;
- N3's role sufficiency;
- the WI counts at real scale.

**Not walked.**
- Fallbacks 2 and 3: upload is blocked there, and fallback 3 is a Google-made key.
- Fallback 1 is optional and free.

**After.** The runbook's Results, and dated notes in ADR 0024, ADR 0023, AGENTS.md and PLAN.md.

---

## 10. The standing rules, as this plan keeps them

- **No new vendored module (31 stay).** It uses `auth.NewCredentials`, `option.WithAuthCredentials`, httptransport, go-yaml in tests, and x/sys/unix, which is already linked on darwin.
- **No exec-allowlist line.**
  - devicekey and `setupblock` have no exec.
  - `gcloudtest` is test-only, and a scan checks that no product package imports it.
- **Standard library and hand-rolled code on the identity path.** That covers the exchange, impersonation and the IAM read client.
- **No ADC in the CLI.** planck and datasphere refuse neither-credential without `Ambient`, and a scan checks that the CLI never sets it (M3b.4).
- **No migration or compatibility work.** A record with no `Identity` is refused from M3b.7, as an unsupported older record, with no remedy that loops. *(2026-12-02, M3b.7: built so: the refusal names no command, and a rehearsal made before M3b.7 is refused too.)*
- **Every cluster write keeps `--plan` and `--confirm`.** The new reader grants are plan facts never covered by `--yes`. `--yes` never selects fallback 3.
- **Tests stay offline.** They use loopback fakes and a local fake gcloud, under the sandbox profile at review rounds.
- **M4 parked.** Non-darwin builds only keep compiling; the walk's second device is on the Mac.
- **Swift moves once, at M3b.12,** with its vectors copied byte for byte.
- **Minimal machine dependencies.** The operator's Mac needs no gcloud, kubectl or Go. The blocks run in Cloud Shell.

---

## 11. Gaps fixed, against each plan

1. **Row ownership.**
   - Plan A split R1, R3 and R10 across its two kube steps, and R5, R6, R7, R8 and R11 across several.
   - Plan B split R9 over .6a and .6b, R16 over .2, .7 and .9, R18 over .3, .7, .10 and .11, and R19 over .3 and .7.
   - Here each row has one owner (§6), and R18 is split only along §7's own semicolons.
2. **Plan B left pending installs unlisted and unwarned for three commits after `install` made them.** It also left the documents, and a mislabelled anchor-expired kind, reachable on real records. Here the documents, kinds and warnings land before `install`.
3. **Plan B's release gate refused `release` without a reader bucket grant,** against the cost pillar. Plan A's N11 is used instead.
4. **Plan B's shared token per role widened GCS from `devstorage.full_control` to `cloud-platform`.** Per-consumer scopes are used instead, as a dated amendment to D5.2.
5. **Plan A's refusal of a record with no `Identity` told the operator to "release it",** which refused too. Here the message names the record as unsupported. The "no `Identity` means M2's shapes" branch is never built, because every record names its routes from M3b.7. *(2026-12-02, M3b.7: built so: "a farcast before M3b.7 wrote it, and that is not supported; nothing was sent".)* *(2026-12-04, M3b.8: it now ends "and that is not supported", without "; nothing was sent", since `recordNamed` also runs on a record re-read after writes.)*
6. **Neither plan ran the read-back after `device renew`.** Here renewal checks that the trust store holds the new anchor alone before committing.
7. **Neither plan could abandon a pending `device add` on a new machine.** `install --abandon` would have printed the whole instance's teardown. Pending entries now carry a kind, and `device add --abandon` prints only that device's providers' teardown.
8. **Fallback 3.**
   - Neither plan checked that the Google-made key names the drawn writer SA.
   - Plan A's block variant would have made the key in Cloud Shell, leaving a secret in its home.

   Here the key's `client_email` must equal the drawn writer, and the key is made in the console and downloaded to the Mac.
9. **Neither plan released a record whose `install` crashed after the hand-off,** with no cluster. M3b.13 tests it.
10. **Plan A first proved the paste, line and verify loop inside `install`.** Plan B's integration test now runs at M3b.6.
11. **Plan A relied on a CLI scan for "ADC out",** while the adapters still fell through to ADC. The `Ambient` switch makes them fail closed, and S11 has one owner.
12. **Plan A's setup line had six fields and dropped the provider IDs.** Here the setup line has DES:1196's eight values, plus a device-coordinates line (with the region, for a new machine's record) and a device line.
13. **Neither plan named a remedy for a write on a reader-only device.** It is now `credential_missing`, naming `device add --role writer`. *(2026-12-04, M3b.8: built so: "'farcast device add %s --role writer' adds it, from M3b.16".)*
14. **Neither plan said how `install` works in JSON mode.** It takes no prompts, the line comes through `--coordinates`, and `--setup-only` prints `{anchors, block, sha256, guide}`.
15. **Plan A changed Swift twice,** for a kind at its M3b.6 and the documents at its M3b.10. Here Swift changes once, at M3b.12.
16. **Plan A made fallback 1 wait on fallback 2.** That dependency was false, and is removed.
17. **Plan B put every narrative record at the end.** Here each step appends dated notes (Q5's default, D10's rule), and M3b.19 sweeps.
18. **N1.**
    - Plan A's record-only summary was the default everywhere, so the human consented on less information wherever a reader existed.
    - Plan B refused everywhere, which removed the interactive path for fallback-3-only instances.

    The hybrid here uses the reader wherever one can exist.
19. **X2's facts, read in the tree.** x/sys/unix is already linked on darwin, through keeper/backup_darwin.go. Its vendored copy has `SYS_GETATTRLIST` and `ATTR_CMN_EXTENDED_SECURITY`, but no getattrlist wrapper. So enforcement is [unverified] and stays a decision, with a spike at M3b.2.
20. **Fallbacks have no STS audience to prove the number.** Their number is checked by `install`'s one `projects.get` as the writer, which D2 allows at install, before it is recorded.
