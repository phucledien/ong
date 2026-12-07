# ADR 0005: M1 scope and deviations from the specification

- Status: accepted
- Date: 2026-12-07

## Context
The specification's schema, interfaces and SQL are "illustrative contracts". This ADR records where M1 differs and why. Each item is meant to stay or is scheduled.

## Deviations

1. **`agents.version` is the journal sequence.** The table has no separate `journal_seq`; one counter serves both optimistic concurrency and ordering.
2. **Inline bounded JSON instead of `request_ref` and `result_ref`.** Effect requests and small structured results (model actions up to 64 KiB, tool output JSON up to 256 KiB) are stored as JSONB in `effect_intents.request` and `effect_receipts.result`. Content produced by tools goes to the artifact store; the database holds its hash and metadata. *Revisit* if real model outputs grow beyond the cap.
3. **`running` is committed separately.** An activation is three transactions: claim, `agent.activated`, decision. `running` is therefore observable in the journal and the projection, as the state diagram requires.
4. **Fixtures live with the scripted provider** (`internal/adapters/model/scripted/fixtures`) so they can be `go:embed`-ed, not in `testdata/models`.
5. **`commands` stores `swarm_id`** rather than a generic `result_ref`. Create is the only idempotent command so far.
6. **`ModelProvider.Generate` has no streaming sink.** Streaming arrives with the first real provider (M4).
7. **No retries in M1.** Retryable provider errors fail the agent, an unknown model outcome fails it, and an unknown tool outcome pauses it. M2-2 adds per-class retry and reconciliation.
8. **No authentication, so the server binds loopback only.** Config validation enforces this until M2-5. (M2: tokens added in ADR 0007; loopback stays.)
9. **Policy limits are stored but partly unenforced.** Steps are enforced. Cost, agent count and depth are validated and stored only (M3; trivially satisfied by single-agent swarms). The docs say so.
10. **No lease heartbeat.** Instead, `effect_timeout + 5s < lease_duration` is enforced. M2-1 adds the heartbeat.
11. **No `specs/` directory.** No formal model has run yet; the plan is in PLAN.md (§17 forbids placeholder `.qnt` files).
12. **No snapshots table.** Replay starts from the beginning (M2-6).
13. **No upgrade-fixture migration test.** Only one migration exists, so there is nothing to upgrade from yet. `TestMigrations` covers a fresh apply, re-running, and detection of an edited file. The first schema change (M2) must add a test that migrates a database populated at version 1. (Done: `TestUpgradeFromV1Data`, ADR 0006.)
14. **No SSE retention or resync response.** Stream rows are never deleted in M1, so a client cannot fall behind retention. An explicit resync response gets designed when retention is introduced.
15. **Postgres JSONB projection.** `agents.state` stores the whole `agent.State`. Columns used in joins and indexes (`status`, `version`, `swarm_id`, `parent_id`) are real columns.

## Validation
Every M1 acceptance criterion is demonstrated by a test listed in docs/test-report.md.
