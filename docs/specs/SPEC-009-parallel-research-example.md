# SPEC-009: Scripted parallel research example (M3 acceptance)

Status: draft (owner review)
Milestone: M3
Lane: full
Depends on: SPEC-001 to SPEC-008

## Problem

M3's done-when is an end-to-end run, not individual features.

## Source of truth

Handover §6.5 (the exact example), §19 M3 done-when, §12 (example create request).

## Pinned contract

- Template `scripted-research-v1` and fixture `two-documents`: planner spawns Research A and B; they run concurrently; synthesis depends on both; a deterministic verifier checks the synthesis; on failure a bounded revision runs; the final artifact is accepted.
- A fixture variant where the verifier fails once, to exercise fix-forward.
- `ong demo --template scripted-research-v1` shows the DAG, the agents, the final artifact and the usage ledger.

## Verification (the M3 done-when)

- Planner dynamically spawns two children; their activations overlap in time (recorded timestamps).
- The join cannot lose a wake-up (covered by SPEC-004 tests, plus this run).
- Synthesis starts only after both children succeeded.
- Evaluator passes; final artifact and budget ledger inspectable over the API and CLI.
- Concurrent agents never exceed grants or budget (ledger assertion).
- Cancellation propagation test on this template.
- SSE with several concurrent writers to one swarm: cursors contiguous, no gap, no duplicate (carried over from M2-7).
- e2e with real binaries; test report and PLAN updated.
