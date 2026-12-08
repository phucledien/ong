# SPEC-008: Swarm completion rules and cancel propagation

Status: draft (owner review)
Milestone: M3
Lane: normal
Depends on: SPEC-001, SPEC-003, SPEC-004

## Problem

Swarm completion is "the root agent finished". With many tasks and agents it must follow required tasks, and cancel must reach descendants.

## Source of truth

Handover §6.4. ADR 0007 (cancel).

## Pinned contract

- A swarm succeeds when every required terminal task succeeded and every quality gate passed; optional tasks never fail a swarm. It fails when required work failed with no recovery path left.
- Cancel (existing endpoint) now: stops admission of new tasks and spawns; cancels all live agents and descendants and pending tasks in one transaction (lock order kept); leaves in-flight effects to finish or reconcile (as in M2).
- The API exposes the distinction: per agent, whether effects were in flight at cancel time.

## Must not change

`TestCancelledAgentLateReceipt` and `TestTerminalAgentNotResurrected` semantics.

## Verification

- Cancel during a running DAG with children mid-call: all agents terminal; late receipts recorded; no new spawn admitted afterwards.
- Optional task failure → swarm still succeeds; required failure → swarm fails.

## Open questions

1. Is "spawn refused after cancel" enough, or must a cancel also release unused budget immediately? Proposed: release when each child is terminal and reconciled (SPEC-002 rule).
