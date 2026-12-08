# PLAN

Milestones follow the original handover specification (§19). Check a box only when the code exists and a test or a recorded run demonstrates it. Evidence for checked items is in [docs/test-report.md](docs/test-report.md).

## M0: Repository foundation ✅

- [x] Go module (`github.com/phucledien/ong`, Go 1.27.4), typed config (defaults → YAML → env → flags), Makefile, Compose, docs, `GET /healthz`.
- [x] Domain agent types, `Decide`/`Apply`, typed errors, time and IDs passed in explicitly (`internal/domain`).
- [x] Scripted model fixtures and deterministic unit tests.
- [x] Docker Compose PostgreSQL 18.7, pinned by digest. Credentials come from a git-ignored `.env`.
- [x] CI runs the same gates against a PostgreSQL service (`.github/workflows/ci.yml`). The first run passed: https://github.com/phucledien/ong/actions/runs/47828890308

Done when: `go build ./...`, `go test ./...` and `go vet ./...` pass, the health endpoint responds, and module boundaries are documented and enforced (`internal/archtest`).

## M1: Durable single-agent vertical slice ✅

- [x] Migration `0001_init.sql`: swarms, agents, agent_events, effect_intents/attempts/receipts, artifacts, work_items, commands and swarm_events. Append-only triggers on the journal, receipts and stream.
- [x] Transactional create (with idempotency key), `SKIP LOCKED` claim, bounded activation, model and tool dispatch, and atomic receipt plus wake-up.
- [x] Content-addressed local artifact store; the safe `text.transform` tool; final output contract validated in the domain.
- [x] HTTP create/list/get/agents/journal and the SSE stream; the CLI `demo`, `create`, `list`, `inspect`, `events` and `migrate`.
- [x] Integration tests on real PostgreSQL; e2e test with real binaries and a server restart.

Done when (all demonstrated): a scripted agent is created; the model requests a deterministic tool; the tool writes an artifact; the model completes and the accepted result persists; journal replay equals the projection; the CLI inspects the full run; after the server restarts, the result can still be retrieved.

### M1 limits, as resolved in M2

The M1 limits (no reaper or heartbeat, no retries, refusing `dispatch_started` effects, no authentication, no artifact download, no snapshots) are resolved below. One remains: `max_cost_microusd`, `max_agents` and `max_depth` are validated and stored but not enforced until M3.

## M2: Recovery and controls (done-when met; operator pause and M2-8 open)

- [x] **M2-1 Lease reaper, heartbeat, activation takeover.** `TestConcurrentClaim`, `TestExpiredLeaseRejectsStaleCommit`, `TestActivationTakeoverAfterCrash`, `TestHeartbeatKeepsLongCallLeased`, `TestLostLeaseCancelsCallAndRecordsNothing`.
- [x] **M2-2 Reclaim and retry policy** per safety class, with persisted backoff, the same operation ID and one receipt per effect ([ADR 0006](docs/adr/0006-recovery-and-retry-policy.md)). `TestUncertainWriteIsNotRetried`, `TestTransientModelFailureRetries`, `TestRetriesAreBounded`, `TestDuplicateDeliveryNotDoubleCommitted`.
- [x] **M2-3 Fault injection** with real SIGKILL at protocol barriers, a fake remote service and `-tags faultinject`. `TestKillBeforeEffectDispatch`, `TestKillAfterRemoteWrite` (continues through reconcile and resume), `TestKillAfterReceiptCommit`, `TestDefaultBinaryHasNoFaultHooks`.
- [x] **M2-4 Cancel and resume** ([ADR 0007](docs/adr/0007-controls-auth-and-artifact-access.md)). `TestCancelledAgentLateReceipt`, `TestTerminalAgentNotResurrected`.
- [ ] **Operator pause.** Not implemented (deviation in ADR 0007): agents pause only on an unknown tool outcome, and resume is its reconciliation.
- [x] **M2-5 Auth and artifact access.** `TestArtifactIsolation`, `TestParseTokensRejectsMalformed`, `TestAPITokensFromEnvironmentOnly`. The loopback-only rule stays.
- [x] **M2-6 Snapshots** every `snapshot_every` events (default 50). `TestSnapshotReplay`. Schema upgrade test on real M1 data: `TestUpgradeFromV1Data`.
- [x] **M2-7 SSE reconnect** across events committed while the client was away: `TestEventReconnect`. "Concurrent writers" to one swarm need several agents, so that part waits for M3.
- [x] Agents waiting on a provider hold no goroutine: `TestWaitingAgentsHoldNoGoroutines` (300 waiting agents, 9 extra goroutines).
- [ ] **M2-8 Operations.** Artifact GC for unreferenced blobs, optional `LISTEN/NOTIFY` wake-up hints, a backup and restore drill, a separate worker binary, and a dead-letter bound for step items that fail deterministically (ADR 0006). Not started; none of these block M3.

Done when (spec §19): real process kill/restart tests pass ✅; stale commit rejected ✅; uncertain write never blindly retried ✅; duplicate delivery not double-committed ✅; terminal agent not resurrected ✅; event stream reconnect works ✅; agents do not stay resident while waiting ✅.

**Recommended next:** M3 starts with the DAG and parent/child spawn under the swarm lock, together with budgets. Abandoned model attempts can be billed and must be counted conservatively (ADR 0006).

## M3: Swarm engine

Split into specs for owner review in [docs/specs/](docs/specs/README.md), with the ticket order in [docs/specs/plan.md](docs/specs/plan.md). No M3 code is written until its spec is approved.

A task DAG with cycle-safe mutation under the swarm lock, and parent/child spawn with atomic limit checks (count, depth, steps). Joins that cannot lose a wake-up when a child finishes first. A budget ledger with reservations in integer micro-USD, provider concurrency limits, deterministic evaluators with bounded fix-forward, and a scripted parallel-research example.

## M4: Operator console and first real model

A read-only operator dashboard over the persisted state and SSE. One real model adapter behind the same port, with fixture tests that stay offline and an opt-in live smoke test. An approval workflow bound to a target digest. Benchmarks with recorded, reproducible numbers.

## M5: Distributed execution and external harnesses

Authenticated remote execution nodes, plus a shared or transferable artifact store. One external coding-harness adapter, with its recovery limits written down. Test receipts bound to an exact revision, and a release gate that needs human approval.

## M6: Density and advanced execution

Measured hibernation and batching, queue fairness if measurements show the need, sandboxed code execution, and expanded formal models. Every optimisation must come with before-and-after evidence.

Do not start a milestone before the previous one is done.

## Formal models (deferred)

The plan for `specs/`, to be created when a checker actually runs: `agent.qnt` (receipts and cancellation), `scheduler.qnt` (lease, fence, wake-up), `budget.qnt` and `dag.qnt`. Until then, invariants are enforced by `checkInvariants` in the domain and by the tests above.
