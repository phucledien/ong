# Durability

What is guaranteed today, and how, and what is not yet.

## Guarantees

- **At-least-once delivery of work items, with fenced commits.** A claim increments the item's `fence`. Every authoritative commit re-reads the item `FOR UPDATE` and requires `state = leased`, the same owner, the same fence and `lease_until > clock_timestamp()`, so leases use database time and never local clocks.
- **Atomic transitions.** Each decision's events, projection update, stream entries, effect intents, work items, swarm status and work-item completion commit in one transaction (`internal/app/journal`).
- **No transaction across I/O.** Model and tool calls happen between transactions. The `dispatch_started` marker and attempt are committed before the call.
- **One logical receipt per effect.** The receipt transaction requires the effect to be `dispatch_started`. `effect_receipts` allows one known outcome per effect and one receipt per attempt.
- **Terminal agents are not resurrected.** `Decide` rejects every command on a terminal agent. The dispatcher records a late receipt with its usage but wakes no one (`TestCancelledAgentLateReceipt`), and a cancelled swarm keeps no runnable work (`TestTerminalAgentNotResurrected`).
- **Leases are recovered.** The reaper requeues expired leases; the next claim increments the fence, so the dead owner's commits are rejected. A heartbeat renews the lease during a call and cancels the call if the lease is lost.
- **One outstanding activation per agent.** A partial unique index on `work_items(agent_id)` covers `agent.step` items that are `ready` or `leased`. Step items have logical keys `step:<agent>:<version>`, and effect items `effect:<effect_id>`; inserts are `ON CONFLICT (logical_key) DO NOTHING`.
- **Idempotent create.** `(owner_id, idempotency_key)` is unique, and the stored request digest must match. Concurrent identical requests return one swarm (tested with 16 racers). A different payload returns 409.
- **Append-only history.** Triggers reject `UPDATE` and `DELETE` on `agent_events`, `effect_receipts` and `swarm_events`.
- **Stream ordering.** Cursors are allocated under the swarm row lock in commit order, so a reader polling `cursor > N` cannot skip a committed event.

## Effect dispatch protocol

1. **TX 1 (`beginDispatch`):** lock swarm, agent, effect and lease, then decide what the claim means. If the effect is terminal or `unknown`, complete the item (duplicate delivery). If the agent is terminal: a `pending` effect becomes `cancelled_before_dispatch`, and a `dispatch_started` one gets an `unknown` receipt. If the effect is `dispatch_started` (the previous owner died after the marker), retry only for classes that may repeat and while attempts remain; otherwise record `unknown` and pause the agent ([ADR 0006](adr/0006-recovery-and-retry-policy.md)). Then insert the attempt and set `dispatch_started`.
2. **Invoke** with no transaction open, with a heartbeat renewing the lease. Recheck the tool registry and the agent's grants first: a denied dispatch is recorded as `definitely_failed` with `policy_denied` or `unknown_tool`.
3. **TX 2:** lock swarm, agent, effect and lease. Either schedule a retry (close the attempt as `retry_scheduled`, return the effect to `pending`, set `available_at` to the backoff), or insert artifact rows, the receipt, the attempt finish and the effect status, then run `Decide(RecordReceipt)` and commit it with the next `agent.step`.

A committed `dispatch_started` means the request **may** have reached the provider.

## Recovery matrix

| Crash point | Expected recovery (spec) | Behaviour and evidence |
|---|---|---|
| Before a transition commits | Nothing visible; activation retries | ✅ The transaction rolls back; the reaper requeues the item. A crash after `agent.activated` is taken over by the reclaimed item with a higher fence (`TestActivationTakeoverAfterCrash`). |
| After intent commit, before the dispatch marker | Effect pending; claim normally | ✅ Real SIGKILL at this barrier; after restart the effect runs once (`TestKillBeforeEffectDispatch`: one remote write, one attempt). |
| After the marker, around the external call | Treat as possibly dispatched | ✅ A non-idempotent write is never repeated: `unknown` receipt, agent paused (`TestKillAfterRemoteWrite` with a real SIGKILL after the remote recorded the write; `TestUncertainWriteIsNotRetried`). Model calls are repeated with the same operation ID (`TestExpiredLeaseRejectsStaleCommit`). |
| After the receipt commits, before acknowledgement | Do not repeat | ✅ The item completes in the receipt transaction; after a SIGKILL right after it, nothing is invoked again (`TestKillAfterReceiptCommit`). |
| Worker loses its lease, then resumes | Reject stale commit | ✅ `CheckLease` rejects the stale receipt after another worker committed (`TestExpiredLeaseRejectsStaleCommit`, `TestLeaseFencing`). A heartbeat that finds the lease gone cancels the call and records nothing (`TestLostLeaseCancelsCallAndRecordsNothing`). |
| Database unavailable during an external response | Keep the uncertainty | ✅ The receipt transaction fails and the effect stays `dispatch_started`; the next claimer applies the reclaim policy. |
| Agent cancelled during an external call | Record a late receipt, no wake-up | ✅ `TestCancelledAgentLateReceipt`. |
| Duplicate delivery of finished work | No double commit | ✅ `TestDuplicateDeliveryNotDoubleCommitted`. |
| Graceful shutdown with calls in flight | Leave them durable | ✅ After `shutdown_grace` the call is abandoned without a receipt (`TestShutdownLeavesInFlightEffectDurable`); recovery then judges it as above. |

Kill tests build `ong-server` with `-tags faultinject`, set `ONG_FAULT_KILL_AT` to a barrier, and use a fake remote in the test process as the witness for duplicate writes. The default binary contains none of this (`TestDefaultBinaryHasNoFaultHooks`).

## Reconciliation

A paused agent waits for an operator. `POST /v1/agents/{id}/resume` (or `ong resume`) records what really happened as a receipt with `source = reconciliation`; the `unknown` receipt stays. The agent continues from that receipt.

## Snapshots and upgrades

The committer stores a projection snapshot each time the version crosses a multiple of `snapshot_every`. Replay from any snapshot plus the later events equals the projection (`TestSnapshotReplay`). `testdata/migrations/v1_populated.sql` is real M1 data; `TestUpgradeFromV1Data` migrates it and requires replay to equal every stored projection.

## Artifacts

`artifactfs.Put` writes to `tmp/`, fsyncs, renames to `objects/sha256/ab/<hash>` and fsyncs the directory. Only then does the receipt transaction insert the `artifacts` row. A crash in between leaves an unreferenced blob, which is harmless; GC is ticket M2-8 (open). `Open` accepts only canonical `sha256/xx/<64 hex>` keys, resolves symlinks, rejects any path outside the store and opens with `O_NOFOLLOW`.

The store is safe only for workers that share the same filesystem. Multi-host artifact storage is M5.

## Backup and restore

Back up the database and the artifact directory **together**. The database refers to blobs by hash.

```bash
docker compose exec -T postgres pg_dump -U ong -Fc ong > ong.dump
tar -C data -czf artifacts.tgz artifacts
# restore: pg_restore into an empty database, then untar artifacts to ONG_ARTIFACT_DIR
```

Restoring an older artifact archive with a newer database can leave references dangling. Restore the matching pair. The restore procedure has not been drilled yet (M2-8, open).
