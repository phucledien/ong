# SPEC-005: Typed parent/child mailbox

Status: draft (owner review)
Milestone: M3
Lane: normal
Depends on: SPEC-003

## Problem

Parents and children have no durable way to exchange requests and results besides the spawn payload and the join result.

## Source of truth

Handover §10 (message types, required fields, dedupe, consumption), §8.1 (`agent_messages`).

## Pinned contract

- Migration adds `agent_messages` with the required fields: ID, swarm, sender, receiver, type, schema version, correlation and causation IDs, payload artifact ref, created and consumed times.
- M3 types: `task.request`, `task.result`, `clarification.request`. (`review.*` and `knowledge.publish` wait for a user.)
- Only parent ↔ child endpoints in the same swarm. Payloads are artifact refs plus a bounded inline summary (size cap in config).
- Sending is part of a step decision; delivering wakes the receiver; consuming is recorded in the same transaction as the step that uses it. Duplicate sends (same ID) are ignored.
- Per-agent pending message cap (`max_pending_messages`).

## Out of scope

Peer-to-peer messaging, rate limits beyond the pending cap.

## Must not change

A message is never consumed without the step that uses it committing.

## Verification

- Unauthorized endpoint (sibling, other swarm) refused.
- Duplicate delivery not double-consumed; a crash between delivery and consumption redelivers.
- Pending cap enforced.
- Negative control: consume outside the step transaction and the crash test must fail.

## Open questions

1. Is the mailbox needed for the M3 done-when at all, or is spawn input + join result enough? Proposed: keep the spec but schedule it last in M3; drop it from M3 if the example in SPEC-009 doesn't use it.
