# SPEC-011: Operator pause (decide: build or drop)

Status: draft (owner review)
Milestone: M2 carry-over
Lane: tiny
Depends on: none

## Problem

The handover lists pause, resume and cancel as operator controls. M2 shipped pause only as the result of an unknown outcome (ADR 0007 deviation).

## Proposed contract (if built)

- `POST /v1/agents/{id}/pause`: a live agent goes to `paused` with reason `operator` at its next step boundary; an in-flight effect finishes and its receipt is held until resume.
- `resume` without an effect ID is accepted only for operator pauses.

## Open questions

1. Build it in M3, or keep the deviation until the M4 console needs it? Proposed: defer to M4; the console is where an operator would press it.
