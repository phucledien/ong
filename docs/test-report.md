# Test report

Updated 2026-12-07 for M2 (branch `m2-recovery`). The M1 results were first recorded on commit `3d0a2ad`. Every result below comes from commands actually run. Nothing is extrapolated.

## Environment

| | |
|---|---|
| Host | Mac mini (Mac16,10), Apple M4, 24 GiB RAM, macOS 27.0 |
| Go | go1.27.4 darwin/arm64 |
| PostgreSQL | 18.7 (Debian 18.7-1.pgdg13+5), `postgres:18@sha256:64c8b0d3…` via OrbStack Docker 27.5.1 |
| Isolation | Each DB test creates and drops its own schema in `ong_test` |
| Model | Scripted provider only. No network, no API keys |

## Commands and results

| Command | Result |
|---|---|
| `make fmt-check` | pass (no unformatted files) |
| `make vet` | pass |
| `go mod verify` | all modules verified |
| `go test -race -count=1 ./internal/...` | pass: 37 tests without a database in 10 packages, plus 9 DB-backed runtime tests (they skip without `ONG_TEST_DATABASE_URL`) |
| `make test-integration` (`-race`, real PostgreSQL) | pass: 26 tests (17 in `tests/integration`, 9 in `internal/app/runtime`) |
| `make test-e2e` (real binaries, real PostgreSQL) | pass: 5 tests (restart, three SIGKILL tests, binary check) |
| `make build` | `bin/ong`, `bin/ong-server` |
| `go test -bench . -benchmem ./internal/domain/...` | `BenchmarkReplay` (13-event journal): 1598 ns/op, 2160 B/op, 47 allocs/op (M1: 1545 ns/op) |

Coverage, unit plus integration (`-coverpkg=./internal/...`, e2e subprocesses not counted): **77.9% of statements** (the same as at M1; fault-injection code is behind a build tag and not counted).

## M1 acceptance criteria and their evidence

| Criterion | Test |
|---|---|
| Scripted agent created; model requests a deterministic tool; tool writes an artifact; model completes; accepted result persists | `tests/integration.TestScriptedAgentCompletes`: the 13-event journal is exact; the artifact bytes equal `strings.ToUpper(goal)` and the SHA-256 matches; 3 effects × 1 attempt × 1 receipt; 7 work items, all done; 15 contiguous stream cursors |
| Journal replay equals projection | `TestReplayMatchesProjection`, in the domain (payloads round-tripped through JSON) and in integration (journal read from PostgreSQL, 4 fixtures, byte-equal JSON) |
| Create idempotency | `TestCreateIdempotency`: 16 concurrent identical requests give 1 swarm and 1 work item; a different payload gives `ErrIdempotencyConflict`; keys are scoped per owner |
| CLI inspects the full run | `tests/e2e`: `ong demo` streams all 15 events and prints the result and journal |
| Restart the server after completion and retrieve the result | `tests/e2e.TestServerRestartPreservesResult`: SIGTERM gives a clean exit (status 0, "stopped" logged); restart; `ong inspect --json` shows `completed` with the artifact ID and SHA-256; `ong list` shows the swarm |
| No external provider required | Every suite runs with the scripted provider only |

## Other behaviour covered

- Failure paths: an ungranted tool gives `policy_denied` and **no tool effect is created**; an unproduced artifact gives `output_contract_violation`; a provider error gives `model_failed` with a `definitely_failed` receipt (`TestFailurePaths`, domain `TestStepFailures`).
- Dispatch-time safety: a grant revoked after the intent is denied at dispatch, so the tool never runs (`TestDispatchRechecksGrants`). The M1 test `TestUncertainDispatchIsNotRetried` encoded "refuse"; M2 replaced it with the reclaim policy tests below.
- Shutdown: a model call still running when `shutdown_grace` expires is abandoned without a receipt. The effect stays `dispatch_started`, the attempt `started` and the agent `waiting_model` (`TestShutdownLeavesInFlightEffectDurable`).
- Quick start: `make migrate`, `make run`, `make demo` and `make bench` were run as written in the README.
- Lease fencing: a leased item is not claimable twice; a stale fence, the wrong owner and an expired lease (database time) are all rejected on check and on complete (`TestLeaseFencing`).
- Append-only triggers on `agent_events` and `swarm_events` (`TestJournalIsAppendOnly`). Migrations are idempotent and an edited migration is detected (`TestMigrations`).
- HTTP: 201, 200 with `Idempotent-Replayed`, 409; 400 for an unknown field, bad JSON, empty goal, bad template, bad fixture or bad policy; 415 for the wrong media type; owner isolation (404 for another owner on every read); journal pagination; SSE from 0 and resumed via `Last-Event-ID: 5` (`TestHTTPAPI`).
- Architecture: the domain imports no I/O packages. This was confirmed by planting `import _ "os"` in `internal/domain/swarm`, which made `TestDomainIsPure` fail, then removing it.
- Manual run: with an SSE client connected, `ong-server` stopped within 1s of SIGTERM. The stream had received all 15 events.

## M2 done-when criteria and their evidence

| Criterion (§19) | Test |
|---|---|
| Real process kill/restart tests pass | `tests/e2e`: `ong-server` built with `-tags faultinject` SIGKILLs itself at a named barrier. The test checks the exit was SIGKILL at that point, restarts without the fault, and counts writes at a fake remote in the test process. `TestKillBeforeEffectDispatch`: effect still `pending`, 0 remote writes, then completed with 1 write and 1 attempt. `TestKillAfterRemoteWrite`: 1 write, effect `dispatch_started`; after restart `unknown`, agent `paused`, still 1 write; then resume completes it, still 1 write, receipts `dispatch:unknown,reconciliation:succeeded`. `TestKillAfterReceiptCommit`: effect `succeeded`; after restart completed, 1 write, 1 attempt per effect |
| Stale commit rejected | `TestExpiredLeaseRejectsStaleCommit`: worker A's lease expires mid-dispatch, B reclaims and commits, A's receipt commit fails with `ErrStaleLease`; 1 receipt. Also `TestActivationTakeoverAfterCrash` (A's decision after B's takeover) and `TestLeaseFencing` |
| Uncertain write never blindly retried | `TestUncertainWriteIsNotRetried` and `TestKillAfterRemoteWrite` |
| Duplicate delivery not double-committed | `TestDuplicateDeliveryNotDoubleCommitted`: a finished model item and a stale step item redelivered; receipts and events unchanged |
| Terminal agent not resurrected | `TestTerminalAgentNotResurrected` (cancel twice, worker run, resume refused, completed swarms not cancellable, cross-owner 404) and `TestCancelledAgentLateReceipt` (receipt and usage recorded, the last event is still `agent.cancelled`) |
| Event stream reconnect works | `TestEventReconnect`: read 1 event, disconnect, the run completes, reconnect with `Last-Event-ID`; cursors 1..N contiguous and equal to the committed count |
| Agents not resident while waiting | `TestWaitingAgentsHoldNoGoroutines`: 300 agents in `waiting_model`, goroutines 4 → 13 |

Other M2 tests: `TestConcurrentClaim` (8 consumers × 20 claims on 40 items: each leased exactly once; run 3× under `-race`), `TestHeartbeatKeepsLongCallLeased` (5s call, 1s lease), `TestLostLeaseCancelsCallAndRecordsNothing`, `TestTransientModelFailureRetries` (2 `retry_scheduled` attempts, 1 receipt, same operation ID), `TestRetriesAreBounded`, `TestSnapshotReplay`, `TestUpgradeFromV1Data` (real M1 dump: 5 agents replay-equal before and after migrating and running the queued swarm), `TestArtifactIsolation` (401s, cross-owner 404s, traversal attempts, verified download headers, tampered blob refused), `TestParseTokensRejectsMalformed`, `TestAPITokensFromEnvironmentOnly`, `TestDefaultBinaryHasNoFaultHooks`, and the domain tests `TestActivationTakeover`, `TestCancelFromAnyLiveState`, `TestResumeAfterUnknownToolOutcome`, `TestRetryClassification`.

## Not tested yet

Operator pause (not implemented), step dead-lettering (not implemented), provider `Retry-After` (not honoured), artifact GC and the backup and restore drill (M2-8), streams with several concurrent writers to one swarm (needs M3's multiple agents), a separate worker binary, and `queryable_write` reconciliation (no tool uses that class). Nothing in this report should be read as evidence for them.

## CI

`.github/workflows/ci.yml` runs fmt-check, vet, `go mod verify`, unit tests (race), integration, e2e and build on `ubuntu-latest` against the pinned PostgreSQL 18.7 service.

- First run, commit `3d0a2ad`: [run 47828890308](https://github.com/phucledien/ong/actions/runs/47828890308) **passed** in 1m18s. The log shows all 12 DB-backed tests passing; none skipped, since `ONG_REQUIRE_DB=1` turns a missing database into a failure.
- M2, PR #1 (branch `m2-recovery`, commit `27bfc42`): [run 47835428727](https://github.com/phucledien/ong/actions/runs/47835428727) **passed**. The log shows 31 verbose tests passing (26 integration, 5 e2e including the three SIGKILL tests built with `-tags faultinject` on Linux) and 0 skipped. `TestWaitingAgentsHoldNoGoroutines` measured 4 → 13 goroutines there as well.
