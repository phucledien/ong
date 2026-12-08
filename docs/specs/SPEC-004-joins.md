# SPEC-004: Parent/child joins without lost wake-ups

Status: draft (owner review)
Milestone: M3
Lane: full
Depends on: SPEC-003

## Problem

A parent that spawned children needs to wait for them without holding a worker, and must not miss a child that finished before the wait was registered.

## Source of truth

Handover §6.3 (join policy, wake-up race), §8.1 (`agent_joins`), §20.1. ADR 0006 (leases).

## Pinned contract

- Migration adds `agent_joins` (parent, generation, policy, status; unique parent and generation) and a membership table (join, child).
- Policies: `all_success` (any child failure fails the join) and `all_terminal`.
- A new agent state `waiting_children` (domain change with invariants). A parent may join only its own descendants.
- Registering a join evaluates current child states **in the same transaction**; if already satisfied, the parent is woken immediately.
- When a child becomes terminal, the same transaction re-evaluates every open join it belongs to and wakes the parent (enqueues its step) if satisfied.
- Waiting holds no goroutine and no lease.
- The parent receives a join result listing each child's terminal status and output artifact refs.

## Out of scope

Peer joins (not in MVP). Timeouts on joins (question 2).

## Must not change

Lock order: swarm → parent agent → child agents (by ID). Waking reuses the one-active-step-item rule.

## Verification

- `TestChildFinishesBeforeJoin`: the child completes before the parent registers; the parent becomes ready.
- `TestJoinDoesNotBlockPool`: with `agent_step_concurrency = 1`, a parent joins and children still run to completion.
- Race test: child completion and join registration interleaved many times (`-count`); no parent left waiting forever.
- Negative control: skip re-evaluation at registration and `TestChildFinishesBeforeJoin` must fail.

## Open questions

1. Under `all_success`, should a failing child cancel its siblings? Proposed: no, the join fails when all are terminal; cancelling is the planner's choice.
2. Join deadline: needed in M3? Proposed: no; `max_wall_time` on the swarm covers it.
