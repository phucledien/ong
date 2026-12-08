# Ticket plan (draft)

Tickets are cut from approved specs only. Status here mirrors the specs; nothing is started until its spec says `approved`.

| Order | Ticket | Spec | Depends on | Size |
|---|---|---|---|---|
| 1 | Worker binary split | [SPEC-012](SPEC-012-operations.md) | none | M |
| 2 | Step dead-letter | [SPEC-010](SPEC-010-step-dead-letter.md) | none | S |
| 3 | Task graph: schema, domain, plan mutation, readiness | [SPEC-001](SPEC-001-task-graph.md) | none | L |
| 4 | Task graph API (`GET /tasks`) and CLI | SPEC-001 | 3 | S |
| 5 | Budget ledger and reservations | [SPEC-002](SPEC-002-budget-ledger.md) | none | L |
| 6 | Usage API (`GET /usage`) and CLI | SPEC-002 | 5 | S |
| 7 | Spawn, limits and delegation | [SPEC-003](SPEC-003-spawn-and-delegation.md) | 3, 5 | L |
| 8 | Joins | [SPEC-004](SPEC-004-joins.md) | 7 | M |
| 9 | Provider concurrency and Retry-After | [SPEC-006](SPEC-006-provider-concurrency.md) | 1, 5 | M |
| 10 | Evaluators and fix-forward | [SPEC-007](SPEC-007-evaluators.md) | 3 | M |
| 11 | Completion rules and cancel propagation | [SPEC-008](SPEC-008-completion-and-cancel-propagation.md) | 7, 8 | M |
| 12 | Parallel research example (M3 acceptance) | [SPEC-009](SPEC-009-parallel-research-example.md) | 4–11 | M |
| 13 | Mailbox (only if 12 needs it) | [SPEC-005](SPEC-005-mailbox.md) | 7 | M |
| — | Artifact GC, backup drill, LISTEN/NOTIFY | SPEC-012 | none | S each |
| — | Operator pause: decide | [SPEC-011](SPEC-011-operator-pause.md) | none | S |

Deferred, no spec yet: `queryable_write` reconciliation (no tool uses that class), context manager compaction (§10; current prompts are small).

M4–M6 stay as one-line epics in [PLAN.md](../../PLAN.md) until M3 is done.
