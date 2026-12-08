# SPEC-010: Dead-letter for step items that keep failing

Status: draft (owner review)
Milestone: M2 carry-over
Lane: normal
Depends on: none

## Problem

A step whose handler fails deterministically is retried every lease period forever (ADR 0006 known limit). With many agents in M3 this becomes noise and load.

## Source of truth

ADR 0006 "Known limits". Handover §7.5.

## Pinned contract

- `work_items.attempts` counts claims of step items; past `max_step_attempts` (config, default 5) the item moves to `dead` and the agent to `failed` with `step_dead_lettered`, or `paused` (question 1).
- A takeover after a crash counts as an attempt.
- Dead items are listed by an operator endpoint or CLI command.

## Verification

- A handler that always errors: after N claims the item is dead, the agent is terminal, no further claims.
- A crash-takeover still completes within the bound.
- Negative control: disable the bound and the test times out.

## Open questions

1. Agent outcome on dead-letter: `failed` or `paused`? Proposed: `paused` with the error, so an operator can resume after a fix.
