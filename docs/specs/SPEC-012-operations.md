# SPEC-012: Operations: artifact GC, backup and restore drill, worker split, wake-up hints

Status: draft (owner review)
Milestone: M2 carry-over
Lane: normal
Depends on: none

## Problem

M2-8 is open: blobs are never collected, backup and restore is untested, the worker cannot run as its own process, and claims rely on polling only.

## Source of truth

Handover §8.3 (backup/restore of DB and artifacts together), §18, §21. PLAN M2-8.

## Pinned contract (each bullet can be its own ticket)

- **Artifact GC**: `ong admin gc` deletes blobs not referenced by any `artifacts` row older than a grace period; dry run by default; never deletes a referenced blob.
- **Backup and restore drill**: a documented, scripted procedure (pg_dump plus the artifact directory, in that order and why), and a test that restores into an empty database and directory and replays every agent.
- **Separate worker binary**: `ong-worker` runs the runtime without HTTP; `ong-server` gains a flag to run without workers. Two processes share the DB; kill tests still pass.
- **LISTEN/NOTIFY**: optional wake-up hint after enqueue; polling stays the source of truth; disabling NOTIFY changes latency only.

## Verification

- GC: referenced blob survives; orphan older than grace removed; dry run removes nothing.
- Restore test as above.
- Two-process run of the M1 demo and a kill test.
- With NOTIFY on, claim latency drops (recorded); with it off, all tests still pass.

## Open questions

1. Are these needed before M3, or alongside? Proposed: worker split before SPEC-006 (multi-worker tests need it); the rest any time.
