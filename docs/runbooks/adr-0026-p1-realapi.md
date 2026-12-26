# ADR 0026 P1: seven tests against a real Kubernetes API server

[ADR 0026](../adr/0026-publishing-an-application.md) puts FarCast's own container, the app's door, into the Pod of a published application, and the certificate renewer writes into a Secret that farcast made. farcast writes to a cluster with forced server-side applies. **Do the door and the certificate survive them?** FarCast's own test server cannot say: it does not follow field ownership or set defaults as a real server does. So these tests run against a real `kube-apiserver` and `etcd` on the keeper VM.

**Status: written 2026-12-24, the seventh test 2026-12-25. Run on 2026-12-25: all seven passed** (*Results*). A later run needs the operator's yes again.

**It costs nothing.** Nothing runs in a cloud. It downloads one archive of 45.1 MB to the keeper VM, unless it is still there, and takes about 30 minutes, most of it for the servers.

## What each test decides

| | Test | Passes when | If it fails |
|---|---|---|---|
| 1 | `TestDoorSurvivesAForcedRun` | the door is whole after a forced run, and the same run again moves nothing | **P3 does not start, and decision 5 is opened again** |
| 2 | `TestDoorSurvivesAStopToZeroAndBack` | the door is there while the kernel has stopped the application, and after a run brings it back | the same |
| 3 | `TestApplyWithoutTheDoorRemovesIt` | container, volumes, port and waiting are all gone | the same |
| 4 | `TestRenewedCertificateSurvivesTheNextApply` | what the renewer wrote is unchanged after farcast's next two applies | the same |
| 5 | `TestApplyWithoutReplicasKeepsAStoppedApplication` | a stopped application stays at 0, and one that runs stays at 1 | `publish rm` and `redeploy` need another way to leave an application stopped (decision 9) |
| 6 | `TestClosedPolicyAdmitsNobody` | the closed policy admits nobody, and still restricts | the policy is written another way. Not one of ADR 0026's five |
| 7 | `TestEmptyRecordsAreMadeOnceAndThenWritten`, since 2026-12-25 | `kernel deploy`'s two empty records are made once, a second create changes nothing, and a later write at an old version is refused | `kernel deploy` makes them another way. Not one of ADR 0026's five |

**Two more are written since 2026-12-25 and have not run.** They belong to P3 and not to P1, and they need a run of their own, with the operator's yes:
- `TestTheEntranceGetsAndLosesItsLoadBalancer`: the Service of the visitors' entrance gets a load balancer, loses it with every field that the server had added, and gets one again.
- `TestEveryRenderedStreamAppliesOnARealServer` has the eight new streams of P3: the entrance open and closed, the renewer, an application's certificate, and the Secrets.

**What they do not show:** that a door answers. This server has no controllers and starts no Pod. That is P4's walk.

## The run

It is the run of [adr-0023-m2-realapi.md](adr-0023-m2-realapi.md), with other tests. Its rules hold here too: what it exposes, the scrub rule, the token that is never printed, and the tree that is never edited. Follow it step by step, with these differences:

- **R0, approval.** The agent presents the same download, account, ports and exposure. The operator's yes counts for this run only.
- **R1, preflight.** Steps 1 to 5 as written. Step 6 is retired. In step 7 build the two binaries from a clean, committed tree, with the Go that `go.mod` names:
  ```bash
  : "${VM:?}" "${RUN:?}"
  if test -n "$(git status --porcelain)"; then echo 'STOP: the tree is not clean'; else git rev-parse HEAD; fi
  env GOWORK=off GOTOOLCHAIN=go1.27.5 GOPROXY=off GOFLAGS=-mod=vendor \
    go test -c -tags realapi -o "$RUN/kube-realapi.test" ./farsight/cli/internal/kube/
  env GOWORK=off GOTOOLCHAIN=go1.27.5 GOPROXY=off GOFLAGS=-mod=vendor \
    go test -c -tags realapi -o "$RUN/cli-realapi.test" ./farsight/cli/internal/cli/
  ```
- **R2 to R5** as written.
- **R6, the run.** Start the forward and set the variables as written there. Then:
  ```bash
  : "${RUN:?}" "${FARCAST_REALAPI_ENDPOINT:?}"
  P1='^(TestDoorSurvivesAForcedRun|TestDoorSurvivesAStopToZeroAndBack|TestApplyWithoutTheDoorRemovesIt|TestRenewedCertificateSurvivesTheNextApply|TestApplyWithoutReplicasKeepsAStoppedApplication|TestClosedPolicyAdmitsNobody)$'
  (cd farsight/cli/internal/kube && "$RUN/kube-realapi.test" -test.run "$P1" -test.v -test.count=1 -test.timeout=15m >"$RUN/p1.out" 2>&1); echo "exit $?"
  grep -E '^ *--- (PASS|FAIL|SKIP)' "$RUN/p1.out"
  grep -cE '^--- (PASS|FAIL)' "$RUN/p1.out"     # must print 6
  ```
  Any other count stops the run, because a test was missed.

  The seventh is in the other package, because it uses what `kernel deploy` itself makes:
  ```bash
  : "${RUN:?}" "${FARCAST_REALAPI_ENDPOINT:?}"
  (cd farsight/cli/internal/cli && "$RUN/cli-realapi.test" -test.run '^TestEmptyRecordsAreMadeOnceAndThenWritten$' -test.v -test.count=1 -test.timeout=5m >"$RUN/records.out" 2>&1); echo "exit $?"
  grep -cE '^--- (PASS|FAIL)' "$RUN/records.out"     # must print 1
  ```
- **The rest of the suite, in the same run.** The twelve tests that [the older runbook](adr-0023-m2-realapi.md) names in R6's M2.9a note have not run against a real server as they now stand. *(They ran in this run, and passed.)* The server is up anyway, so run them too, with the two patterns and the counts given there. `TestEveryRenderedStreamAppliesOnARealServer` then also covers what `run` renders since P1.
- **R7** is retired.
- **R8, results.** The fact lines of `$RUN/p1.out` and `$RUN/records.out`, and of the older suite's files, go into the Results below. Nothing else.
- **R9, teardown,** as written.

## Results

### Run 1, 2026-12-25

**All seven passed. P3 may start when the operator says so, and decision 5 stands.**

- Built on the Mac from 0c35a16, on a clean tree. The servers ran as the VM's existing account, at the operator's yes in the session.
- Versions: `kube-apiserver` v1.36.2, `etcd` 3.6.8, `kubectl` v1.36.2.
- The archive: 47,304,572 bytes. Its sha512 equalled the `.sha512` asset and, by the operator's comparison, `envtest-releases.yaml`.
- **Teardown:** every step and every check passed at the first try.
- **Agent-side variations, none changing what was tested:** `ssh -o BatchMode=yes`, `curl -sS` and `scp -q`; the forward ran as a background job of the agent's shell with `-o ServerAliveInterval=30`; shorter time limits for the test programs, which none came near; the archive's listing and the listeners were printed as types, names and addresses only.
- macOS first refused the connection to the VM, until the operator allowed `claude` under Local Network. It is an entry of its own beside `Claude`, and an update of Claude Code may clear it.

| | Test | Result |
|---|---|---|
| 1 | `TestDoorSurvivesAForcedRun` | PASS: container, three volumes and Service port of the door are there after a forced run, and the run moved no generation |
| 2 | `TestDoorSurvivesAStopToZeroAndBack` | PASS: the door is there at zero copies and after the run that brought it back |
| 3 | `TestApplyWithoutTheDoorRemovesIt` | PASS: container, volumes and port are gone, and the grace period is 30 again |
| 4 | `TestRenewedCertificateSurvivesTheNextApply` | PASS: the Secret keeps the renewer's two keys over farcast's next two applies, with `farcast/Apply` and `concourse-renewer/Update` as its entries |
| 5 | `TestApplyWithoutReplicasKeepsAStoppedApplication` | PASS, all three cases: `redeploy` and `publish rm` leave 0 at 0, and one that runs stays at 1 |
| 6 | `TestClosedPolicyAdmitsNobody` | PASS: no rule, type `Ingress` |
| 7 | `TestEmptyRecordsAreMadeOnceAndThenWritten` | PASS for both records: a second create is 409 `AlreadyExists`, and a write at the empty record's version after another write is 409 `Conflict` |

**The rest of the suite** ran on the same server: [Run 3 of the older runbook](adr-0023-m2-realapi.md), twelve tests, all passed.

**What it does not show:** that a door answers. This server has no controllers, starts no Pod and has none of Autopilot's admission. That is P4's walk.
