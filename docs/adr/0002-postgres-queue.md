# ADR 0002: PostgreSQL as state store and work queue

- Status: accepted
- Date: 2026-12-07

## Context
The runtime needs transactions that span state, journal, queue and effect intents. A separate broker would bring back the dual-write problem.

## Decision
- PostgreSQL 18.7 (`postgres:18`, pinned by digest in `compose.yaml`) is the only stateful dependency.
- `work_items` is the queue. Claims use `FOR UPDATE SKIP LOCKED` ordered by `(priority DESC, available_at, id)`. The claim increments `fence` and sets `lease_until` from `clock_timestamp()`.
- `effect_intents` plus `work_items` form the transactional outbox. There is no separate outbox table.
- Polling is the correctness mechanism. `LISTEN/NOTIFY` may be added later as a hint only.
- Migrations are plain SQL files, embedded and checksummed, applied by a small runner under an advisory lock. No migration library.

## Alternatives
Redis, NATS or Kafka queues (dual write, a second failure domain), or a migration library (an extra dependency, less inspectable).

## Consequences
Every authoritative transaction locks the swarm row, so commits serialize per swarm. Contention will show first on a single hot swarm. That gets measured before any change (§21).

## Validation
`TestLeaseFencing` (claim exclusivity, stale fence, wrong owner, expired lease) and `TestCreateIdempotency` (16 concurrent creates) run against PostgreSQL 18.7.
