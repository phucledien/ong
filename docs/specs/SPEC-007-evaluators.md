# SPEC-007: Deterministic evaluators and bounded fix-forward

Status: draft (owner review)
Milestone: M3
Lane: full
Depends on: SPEC-001

## Problem

Nothing checks a result before it is accepted beyond the output contract. M3 needs quality gates that can trigger a bounded revision.

## Source of truth

Handover §6.1 (`awaiting_review`), §6.4 (quality gates), §6.5 (verify → revise → re-evaluate as new tasks, not a cycle).

## Pinned contract

- Evaluator = a deterministic, pure check registered by name (no model): e.g. "artifact is valid JSON matching schema", "contains all required sections", "cites every input artifact".
- A task with an `acceptance_spec` moves to `awaiting_review` when produced; the runtime runs its evaluators (as a work item, no agent) and records a verdict event.
- Pass → `succeeded`. Fail → if revisions remain (`max_revisions`, default 1), a new revision task is added by plan mutation (SPEC-001) with the failure report as input, and a new evaluation follows; otherwise the task `failed`.
- The revision count is bounded and stored; no cyclic edges.

## Out of scope

Model-based judges (later, they are not deterministic). Human review (M4 approvals).

## Verification

- Pass path, fail → revise → pass path, fail beyond bound → failed.
- Evaluator crash/redelivery records one verdict.
- Negative control: remove the revision bound and the "fail beyond bound" test must loop and fail.

## Open questions

1. Which evaluators ship in M3? Proposed: JSON-schema and required-sections, enough for the SPEC-009 example.
