# SPEC-001: Task graph (DAG) and readiness

Status: draft (owner review)
Milestone: M3
Lane: full
Depends on: none

## Problem

A swarm today is one root agent with no notion of tasks. M3 needs a persisted task graph whose readiness drives work, mutated safely while agents run.

## Source of truth

Handover §6.1 (task states), §6.2 (DAG operations), §6.4 (completion), §8.1 (`tasks`, `task_dependencies`), §12 (`GET /v1/swarms/{id}/tasks`), §20.1. ADR 0002 (queue), ADR 0006.

## Pinned contract

- Migration adds `tasks` and `task_dependencies` (same-swarm FKs, no self-edge, reverse-lookup index). Task status: `pending, ready, running, awaiting_review, succeeded, failed, cancelled, blocked`. Tasks carry `required` (bool), `priority`, `version`, `input_ref`, `output_ref`, `acceptance_spec`.
- Task state transitions live in a new pure domain package (`internal/domain/task`) with `Decide`/`Apply` and invariant checks, like `agent`.
- Graph changes go through one validated "plan mutation" command (add tasks, add edges, cancel/replace eligible tasks) under the **swarm row lock**. All referenced tasks must be in the same swarm; a mutation that would create a cycle is rejected whole.
- Edges into a task that has started (`running` or later) are frozen; amending means adding new tasks or cancelling/replacing eligible ones.
- Only `succeeded` satisfies a dependency. A failed or cancelled predecessor of a required successor moves it to `blocked`; nothing succeeds implicitly.
- When a task's last predecessor succeeds, it becomes `ready` and its work item is inserted **in the same transaction**.
- Ready tasks with equal priority and availability are ordered deterministically (by creation order, then ID).
- Task changes emit swarm events so SSE clients see them.
- `GET /v1/swarms/{id}/tasks` returns nodes and edges, owner-scoped (404 for another owner).

## Out of scope

Who creates tasks (planner via spawn, SPEC-003), evaluator tasks (SPEC-007), swarm completion rules (SPEC-008).

## Must not change

The single-agent template must still work with no tasks (or one implicit task). M1/M2 tests stay green unchanged.

## Verification

- `TestConcurrentDAGEdges`: two mutations that together form a cycle, run concurrently on real PostgreSQL; exactly one commits.
- `TestDAGFailurePropagation`: a failed required predecessor blocks its successors; the swarm does not succeed.
- Domain unit tests for every task transition; replay equals projection.
- Readiness atomicity: the work item exists iff the task is `ready` after each commit.
- Negative control: take the cycle check out of the swarm lock and `TestConcurrentDAGEdges` must fail (run under `-count=20`).

## Open questions

1. Is a task always assigned to exactly one agent, or can a task exist without an agent (e.g. an evaluator task run by the runtime)? Proposed: `agent_id` nullable; deterministic evaluator tasks have none.
2. Should the existing root agent get an implicit root task, so every swarm has a graph? Proposed: yes, created by `CreateSwarm` in the same transaction, migrated for existing swarms.
