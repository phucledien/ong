# PLAN

Milestones follow the original handover specification (§19). Check a box only when the code exists and a test or a recorded run demonstrates it. Evidence for checked items is in [docs/test-report.md](docs/test-report.md).

## M0: Repository foundation (done locally; CI pending its first run)

- [x] Go module (`github.com/phucledien/ong`, Go 1.27.4), typed config (defaults → YAML → env → flags), Makefile, Compose, docs, `GET /healthz`.
- [x] Domain agent types, `Decide`/`Apply`, typed errors, time and IDs passed in explicitly (`internal/domain`).
- [x] Scripted model fixtures and deterministic unit tests.
- [x] Docker Compose PostgreSQL 18.7, pinned by digest. Credentials come from a git-ignored `.env`.
- [ ] CI workflow running the same gates against a PostgreSQL service (`.github/workflows/ci.yml`): written, not yet run on GitHub.

Done when: `go build ./...`, `go test ./...` and `go vet ./...` pass, the health endpoint responds, and module boundaries are documented and enforced (`internal/archtest`).

## M1: Durable single-agent vertical slice ✅

- [x] Migration `0001_init.sql`: swarms, agents, agent_events, effect_intents/attempts/receipts, artifacts, work_items, commands and swarm_events. Append-only triggers on the journal, receipts and stream.
- [x] Transactional create (with idempotency key), `SKIP LOCKED` claim, bounded activation, model and tool dispatch, and atomic receipt plus wake-up.
- [x] Content-addressed local artifact store; the safe `text.transform` tool; final output contract validated in the domain.
- [x] HTTP create/list/get/agents/journal and the SSE stream; the CLI `demo`, `create`, `list`, `inspect`, `events` and `migrate`.
- [x] Integration tests on real PostgreSQL; e2e test with real binaries and a server restart.

Done when (all demonstrated): a scripted agent is created; the model requests a deterministic tool; the tool writes an artifact; the model completes and the accepted result persists; journal replay equals the projection; the CLI inspects the full run; after the server restarts, the result can still be retrieved.

### Known M1 limits (by design, fixed in M2)

- **No lease reaper or heartbeat.** If a process dies mid-activation or mid-effect, its work item stays `leased` and the agent does not progress. Nothing is lost or duplicated, but recovery is manual until M2.
- **No retries.** `rate_limited` and `transient` provider errors are recorded as `definitely_failed`, so the agent fails. An `unknown` model outcome also fails the agent. An `unknown` tool outcome pauses it, and there is no resume API yet.
- An effect found in `dispatch_started` when claimed is refused, not retried. This can only happen after a crash.
- **No authentication.** The server refuses to bind a non-loopback address. All requests act as the configured `owner_id`.
- `max_cost_microusd`, `max_agents` and `max_depth` are validated and stored but not enforced: budgets arrive in M3, and an M1 swarm has exactly one agent. Steps are enforced (`min(max_steps_per_agent, max_total_steps)`).
- No artifact download endpoint (`GET /v1/artifacts/{id}`, M2). The API returns artifact metadata and the SHA-256.
- No snapshots: replay always starts from the first event. This is fine at M1 journal sizes (13 events per run).

## M2: Recovery and controls (next)

Prioritized tickets:

1. **M2-1 Lease reaper, heartbeat, activation takeover.** Re-enable expired `agent.step` items. Let `Activate` take over a `running` agent whose activation fence is older. Heartbeat extends only an unexpired lease with a matching owner and fence. Tests: `TestConcurrentClaim`, `TestExpiredLeaseRejectsStaleCommit` (full handler path).
2. **M2-2 Effect reconciliation and retry.** Per-safety-class policy for `dispatch_started` and `unknown` (§7.3). Persist backoff in `available_at` with jitter. Add a model retry policy with a new attempt and the same `operation_id`.
3. **M2-3 Fault-injection harness.** Real subprocess kill at protocol barriers, plus a fake remote service with its own storage. Tests: `TestKillBeforeEffectDispatch`, `TestKillAfterRemoteWrite`, `TestKillAfterReceiptCommit`. Hooks are test-only.
4. **M2-4 Cancel, pause, resume.** `POST /v1/swarms/{id}/cancel` and `POST /v1/agents/{id}/resume`. Test: `TestCancelledAgentLateReceipt`. The domain already ignores late receipts for terminal agents, and the dispatcher already cancels pending effects of terminal agents.
5. **M2-5 Auth and artifact access.** A bearer token resolves to an owner, compared in constant time. `GET /v1/artifacts/{id}`. Test: `TestArtifactIsolation`. Lift the loopback-only rule only together with a documented TLS setup.
6. **M2-6 Snapshots.** `agent_snapshots` every 100 events, with replay-from-snapshot tests.
7. **M2-7 SSE under concurrent writers.** `TestEventReconnect` with concurrent writers. Resuming from a cursor is already tested.
8. **M2-8 Operations.** Artifact GC for unreferenced blobs, optional `LISTEN/NOTIFY` wake-up hints, and a backup/restore drill.

**Recommended next ticket: M2-1 together with M2-3.** The reaper is the change most likely to introduce a stale-commit bug, so it should land with the kill/restart harness that proves it.

## M3: Swarm engine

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
