# Test report

Run on 2026-12-07 on the commit that introduced M0 and M1. Every result below comes from commands actually run. Nothing is extrapolated.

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
| `go test -race -count=1 ./internal/...` (no DB) | pass: 31 tests in 10 packages; 2 DB-backed runtime tests skip without `ONG_TEST_DATABASE_URL` and run in the next row |
| `make test-integration` (`-race`, real PostgreSQL) | pass: 11 tests (9 in `tests/integration`, 2 in `internal/app/runtime`) |
| `make test-e2e` (real binaries, real PostgreSQL) | pass: 1 test |
| `make build` | `bin/ong`, `bin/ong-server` |
| `go test -bench . -benchmem ./internal/domain/...` | `BenchmarkReplay` (13-event journal): 1545 ns/op, 2160 B/op, 47 allocs/op |

Coverage, unit plus integration (`-coverpkg=./internal/...`, e2e subprocesses not counted): **77.9% of statements**.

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
- Dispatch-time safety: an effect already `dispatch_started` is refused on re-claim, with no new attempt and no receipt (`TestUncertainDispatchIsNotRetried`). A grant revoked after the intent is denied at dispatch, so the tool never runs (`TestDispatchRechecksGrants`).
- Shutdown: a model call still running when `shutdown_grace` expires is abandoned without a receipt. The effect stays `dispatch_started`, the attempt `started` and the agent `waiting_model` (`TestShutdownLeavesInFlightEffectDurable`).
- Quick start: `make migrate`, `make run`, `make demo` and `make bench` were run as written in the README.
- Lease fencing: a leased item is not claimable twice; a stale fence, the wrong owner and an expired lease (database time) are all rejected on check and on complete (`TestLeaseFencing`).
- Append-only triggers on `agent_events` and `swarm_events` (`TestJournalIsAppendOnly`). Migrations are idempotent and an edited migration is detected (`TestMigrations`).
- HTTP: 201, 200 with `Idempotent-Replayed`, 409; 400 for an unknown field, bad JSON, empty goal, bad template, bad fixture or bad policy; 415 for the wrong media type; owner isolation (404 for another owner on every read); journal pagination; SSE from 0 and resumed via `Last-Event-ID: 5` (`TestHTTPAPI`).
- Architecture: the domain imports no I/O packages. This was confirmed by planting `import _ "os"` in `internal/domain/swarm`, which made `TestDomainIsPure` fail, then removing it.
- Manual run: with an SSE client connected, `ong-server` stopped within 1s of SIGTERM. The stream had received all 15 events.

## Not tested yet (M2)

The dispatcher's late-receipt and `cancelled_before_dispatch` paths (unreachable until cancel exists), process-kill recovery at each protocol barrier, lease expiry during a live handler (no reaper yet), concurrent claim races across processes, cancel, pause and resume, artifact download authorization, snapshot replay, and SSE under concurrent writers. These are tickets M2-1 to M2-7 in [PLAN.md](../PLAN.md). Nothing in this report should be read as evidence for them.

## CI

`.github/workflows/ci.yml` runs fmt-check, vet, `go mod verify`, unit tests (race), integration, e2e and build on `ubuntu-latest` against the pinned PostgreSQL 18.7 service.

- First run, commit `3d0a2ad`: [run 47828890308](https://github.com/phucledien/ong/actions/runs/47828890308) **passed** in 1m18s. The log shows all 12 DB-backed tests passing; none skipped, since `ONG_REQUIRE_DB=1` turns a missing database into a failure.
