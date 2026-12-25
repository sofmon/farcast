# ADR 0026 P1: five tests against a real Kubernetes API server

[ADR 0026](../adr/0026-publishing-an-application.md) puts FarCast's own container, the app's door, into the Pod of a published application, and the certificate renewer writes into a Secret that farcast made. farcast writes to a cluster with forced server-side applies. **Do the door and the certificate survive them?** FarCast's own test server cannot say: it does not follow field ownership or set defaults as a real server does. So these tests run against a real `kube-apiserver` and `etcd` on the keeper VM.

**Status: written 2026-12-24, the seventh test 2026-12-25; not run.** The run needs the operator's yes.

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
- **The rest of the suite, in the same run.** The twelve tests that [the older runbook](adr-0023-m2-realapi.md) names in R6's M2.9a note have not run against a real server as they now stand. The server is up anyway, so run them too, with the two patterns and the counts given there. `TestEveryRenderedStreamAppliesOnARealServer` then also covers what `run` renders since P1.
- **R7** is retired.
- **R8, results.** The fact lines of `$RUN/p1.out` and `$RUN/records.out`, and of the older suite's files, go into the Results below. Nothing else.
- **R9, teardown,** as written.

## Results

None yet.
