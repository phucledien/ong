# Specs

One spec per unit of work. Each spec is reviewed and approved by the owner before any code is written for it. Approved specs become tickets (see [plan.md](plan.md)); a ticket's PR cites its spec and may not widen it.

Status values: `draft (owner review)` → `approved` → `done` (with the PR link). An approved spec changes only through a PR that edits it.

The handover specification is private and not in this repo. Specs cite its sections as "handover §N" and paraphrase; they never copy it.

## Lanes

`Lane` says how much review a spec gets, as in the ticket-loop kit:

| Lane | When | Needs |
|---|---|---|
| tiny | A decision or small change, no new behaviour worth a design | The spec, one PR |
| normal | A feature inside the current milestone that does not touch the core guarantees | Approved spec, tickets with tests |
| full | Touches durability, locking, money, permissions or security | Approved spec, tickets with tests, and a separate review pass before merge |

## Sections every spec has

- **Problem**: what is missing today.
- **Source of truth**: handover sections, ADRs and earlier specs it builds on.
- **Pinned contract**: the behaviour that must hold, as checkable bullets.
- **Out of scope**: what this spec deliberately does not do.
- **Must not change**: invariants from earlier work it must keep (the global list below always applies).
- **Verification**: named tests, and a negative control (one thing to break that must turn a test red).
- **Open questions**: decisions the owner must make before approval. A spec with open questions is not approvable.

## Invariants that always apply

1. The domain (`internal/domain`) does no I/O; `TestDomainIsPure` stays green.
2. Journals, receipts and `swarm_events` are append-only; replay equals projection for every agent.
3. Lock order is swarm → agents (by ID) → effects → work items. New tables slot into this order explicitly.
4. One receipt per effect for its final outcome; reconciliation receipts are the only addition.
5. A non-idempotent write that may have been dispatched is never repeated (ADR 0006).
6. Lease fences: any commit from a stale lease is rejected.
7. No network, paid keys or LLM in tests; scripted provider only.
8. Money is integer micro-USD.
