# SPEC-002: Budget ledger, reservations and usage accounting

Status: draft (owner review)
Milestone: M3
Lane: full
Depends on: none

## Problem

`max_cost_microusd` is validated and stored but not enforced. Model retries can double-bill (ADR 0006). M3 needs atomic reservations before dispatch and an inspectable ledger.

## Source of truth

Handover §11.1, §11.2, §8.1 (`budgets`, `budget_reservations`, `usage_ledger`), §12 (`GET /v1/swarms/{id}/usage`), §20.1. ADR 0006 consequences.

## Pinned contract

- Migration adds `budgets` (hierarchical via `parent_id`, non-negative `limit`, `spent`, `reserved`), `budget_reservations` (unique per operation and budget; status `held`, `settled`, `released`, each transition once) and `usage_ledger` (unique idempotency key per receipt).
- Before an effect is dispatched (in `beginDispatch`, under the budget row lock, which joins the lock order after the swarm row), the runtime reserves the effect's upper-bound cost. If `spent + reserved + estimate > limit`, the effect is **not dispatched**; it fails with `budget_exceeded` and the agent fails (or pauses; see question 1).
- The receipt transaction settles the reservation: actual cost goes to `spent`, the rest of the hold is released, and one `usage_ledger` row is written.
- A retry needs its own reservation. An abandoned attempt (worker died mid-call) keeps its reservation as spent at the estimate: conservative.
- If actual cost exceeds the estimate, the overage is recorded as spent and the budget is frozen (no new admissions). Accounting is never trimmed to fit the cap.
- Child budgets reserve their allocation from the parent once; child spend counts against that allocation only; unused allocation returns to the parent when the child is terminal and has no unresolved effects.
- The scripted provider declares exact synthetic usage and cost per turn so tests can assert exact numbers.
- `GET /v1/swarms/{id}/usage` returns budgets, reservations and ledger rows, owner-scoped.

## Out of scope

Real provider pricing (M4). Provider concurrency limits (SPEC-006).

## Must not change

Effect and receipt invariants; a budget rejection happens before the dispatch marker, so no effect is left `dispatch_started` by it.

## Verification

- `TestConcurrentBudgetReservation`: N parallel reservations near the cap; the accepted total never exceeds the limit and rejected effects never dispatch (scripted provider call count).
- Ledger roll-up test: parent + children; sum of spent equals the sum of ledger rows; unused child allocation returns exactly once.
- Abandoned attempt test: kill (fault hook) during a model call, restart, the retry reserves again, total spent includes the abandoned estimate.
- Overage test: the scripted provider reports cost above estimate; recorded in full; next admission refused.
- Negative control: reserve outside the row lock and `TestConcurrentBudgetReservation` must fail.

## Open questions

1. On `budget_exceeded`, should the agent **fail** or **pause** for an operator to raise the limit? Proposed: fail (no "raise budget" command exists yet).
2. Is the estimate for a model call `max_output_tokens × price + input tokens × price` from config, or a fixed per-call amount from the template? Proposed: per-provider price table in config; the scripted provider's table is in its fixture.
