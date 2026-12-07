# Durability

What is guaranteed today, and how, and what is not yet.

## Guarantees in M1

- **At-least-once delivery of work items, with fenced commits.** A claim increments the item's `fence`. Every authoritative commit re-reads the item `FOR UPDATE` and requires `state = leased`, the same owner, the same fence and `lease_until > clock_timestamp()`, so leases use database time and never local clocks.
- **Atomic transitions.** Each decision's events, projection update, stream entries, effect intents, work items, swarm status and work-item completion commit in one transaction (`internal/app/journal`).
- **No transaction across I/O.** Model and tool calls happen between transactions. The `dispatch_started` marker and attempt are committed before the call.
- **One logical receipt per effect.** The receipt transaction requires the effect to be `dispatch_started`. `effect_receipts` allows one known outcome per effect and one receipt per attempt.
- **Terminal agents are not resurrected.** `Decide` rejects every command on a terminal agent (tested). The dispatcher records a late receipt with its usage but wakes no one. That path is implemented but untested until cancel exists (M2-4).
- **One outstanding activation per agent.** A partial unique index on `work_items(agent_id)` covers `agent.step` items that are `ready` or `leased`. Step items have logical keys `step:<agent>:<version>`, and effect items `effect:<effect_id>`; inserts are `ON CONFLICT (logical_key) DO NOTHING`.
- **Idempotent create.** `(owner_id, idempotency_key)` is unique, and the stored request digest must match. Concurrent identical requests return one swarm (tested with 16 racers). A different payload returns 409.
- **Append-only history.** Triggers reject `UPDATE` and `DELETE` on `agent_events`, `effect_receipts` and `swarm_events`.
- **Stream ordering.** Cursors are allocated under the swarm row lock in commit order, so a reader polling `cursor > N` cannot skip a committed event.

## Effect dispatch protocol

1. **TX 1:** lock agent, effect and lease. If the effect is already terminal, complete the item (duplicate delivery). If the agent is terminal, mark the effect `cancelled_before_dispatch`. If the effect is `dispatch_started` or `unknown`, **refuse** (reconciliation is M2). Otherwise insert the attempt and set `dispatch_started`.
2. **Invoke** with no transaction open. Recheck the tool registry and the agent's grants first: a denied dispatch is recorded as `definitely_failed` with `policy_denied` or `unknown_tool`.
3. **TX 2:** lock swarm, agent, effect and lease. Insert artifact rows, the receipt, the attempt finish and the effect status, then run `Decide(RecordReceipt)` and commit it with the next `agent.step`.

A committed `dispatch_started` means the request **may** have reached the provider.

## Recovery matrix: M1 status

| Crash point | Expected recovery (spec) | M1 behaviour |
|---|---|---|
| Before a transition commits | Nothing visible; activation retries | ✅ The transaction rolls back. ⚠️ The work item stays `leased` until M2's reaper re-enables it. |
| After intent commit, before the dispatch marker | Effect pending; claim normally | ✅ The intent and its work item are durable. ⚠️ The same reaper caveat applies if the item was already claimed. |
| After the marker, around the external call | Treat as possibly dispatched | ✅ Never retried blindly: a re-claim refuses `dispatch_started`, with no new attempt and no receipt (`TestUncertainDispatchIsNotRetried`). ⚠️ No reconciliation path yet (M2-2). |
| After the receipt commits, before acknowledgement | Do not repeat | ✅ The item completes in the same transaction as the receipt, so there is nothing to repeat. |
| Worker loses its lease, then resumes | Reject stale commit | ✅ `CheckLease` rejects it (owner, fence and expiry tested in `TestLeaseFencing`). |
| Database unavailable during an external response | Keep the uncertainty | ✅ The receipt transaction fails and the effect stays `dispatch_started`. |
| Agent cancelled during an external call | Record a late receipt, no wake-up | Domain: ✅ tested (`TestTerminalAgentRejectsEverything`). Dispatcher late-receipt and `cancelled_before_dispatch` paths: implemented but **not tested**, because nothing can make an agent terminal while an effect is pending until cancel exists (M2-4). |
| Graceful shutdown with calls in flight | Leave them durable | ✅ Handlers get `shutdown_grace` (15s). After that the call is abandoned without a receipt. The effect stays `dispatch_started` and the attempt stays `started` (`TestShutdownLeavesInFlightEffectDurable`). |

Process-kill tests at each barrier are ticket M2-3. Today the restart path is proven only after a **clean** completion (`tests/e2e`).

## Artifacts

`artifactfs.Put` writes to `tmp/`, fsyncs, renames to `objects/sha256/ab/<hash>` and fsyncs the directory. Only then does the receipt transaction insert the `artifacts` row. A crash in between leaves an unreferenced blob, which is harmless; GC is ticket M2-8. `Open` accepts only canonical `sha256/xx/<64 hex>` keys, resolves symlinks, rejects any path outside the store and opens with `O_NOFOLLOW`.

The store is safe only for workers that share the same filesystem. Multi-host artifact storage is M5.

## Backup and restore

Back up the database and the artifact directory **together**. The database refers to blobs by hash.

```bash
docker compose exec -T postgres pg_dump -U ong -Fc ong > ong.dump
tar -C data -czf artifacts.tgz artifacts
# restore: pg_restore into an empty database, then untar artifacts to ONG_ARTIFACT_DIR
```

Restoring an older artifact archive with a newer database can leave references dangling. Restore the matching pair. The restore procedure has not been drilled yet (M2-8).
