# SPEC-006: Provider concurrency limits and Retry-After

Status: draft (owner review)
Milestone: M3
Lane: normal
Depends on: SPEC-002

## Problem

`model_concurrency` and `tool_concurrency` are process-local at best, and a provider's `Retry-After` is ignored (ADR 0006 known limit). Parallel agents can storm a provider.

## Source of truth

Handover §11.1 (concurrency must be DB-backed where multi-worker safety needs it), §7.5, §20.2 (429s, no retry storm). ADR 0006.

## Pinned contract

- Admission limits per provider (and per tool class) counted across all workers in PostgreSQL (count of leased dispatch items per provider, checked at claim), not in process memory.
- A claim that would exceed the limit leaves the item `ready`; it is not a failure and does not consume an attempt.
- A provider error carrying a retry hint sets `available_at` to the later of the hint and the computed backoff, capped by `retry_max_delay`.
- The scripted provider can emit 429 with a hint.

## Out of scope

Fairness between swarms (M6, only if measured).

## Must not change

Retry classification and one-receipt-per-effect (ADR 0006).

## Verification

- Two worker processes, limit 2, 6 concurrent model effects: never more than 2 in flight (recorded by the scripted provider).
- Retry-After honoured: rescheduled `available_at` ≥ hint.
- Negative control: count in process memory and the two-worker test must fail.

## Open questions

1. Is a per-provider limit enough, or per (provider, model)? Proposed: per provider in M3.
