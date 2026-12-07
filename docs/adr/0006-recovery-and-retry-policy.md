# ADR 0006: Recovery, retry and reclaim policy

- Status: accepted
- Date: 2026-12-07
- Milestone: M2

## Context

M1 refused any effect it found already `dispatch_started` ("reconciliation is
not implemented") and had no heartbeat or lease reaper, so a dead worker
stranded its work forever and a call had to fit inside one lease. M2 needs
crash recovery that never repeats an uncertain non-idempotent write, never
double-commits a redelivered item, and never resurrects a terminal agent.

## Decision

1. **The reaper only requeues.** `RequeueExpired` returns expired leases to
   `ready`; the next claim increments the fence, so the dead owner's commits
   fail `CheckLease`. The reaper decides nothing about effects.
2. **One place decides what a claim means:** `beginDispatch` in
   `internal/app/runtime/effect.go`, under the swarm → agent → effect → work
   item locks:
   - effect terminal or `unknown` → duplicate delivery; complete the item;
   - agent terminal, effect `pending` → `cancelled_before_dispatch`;
   - agent terminal, effect `dispatch_started` → record an `unknown`
     receipt (the agent is not woken);
   - effect `dispatch_started` (the previous owner died after the marker):
     retry only if `effect.RetryAfterUncertainDispatch(class)` holds and the
     attempt budget remains; otherwise record `unknown` with
     `uncertain_dispatch` (or `max_attempts_exceeded`) and pause the agent.
3. **Which classes may be repeated after an uncertain dispatch:** `read_only`,
   `idempotent_write` and `model` (a model call may be billed twice; the
   usage of the abandoned attempt is lost with it). `non_idempotent_write`
   never is. `queryable_write` takes the conservative path too: no tool
   uses it yet, so there is no reconciler interface; adding one is a later
   decision.
4. **Retries keep one receipt per effect.** A retryable failure closes the
   attempt with outcome `retry_scheduled`, returns the effect to `pending`
   and reschedules the work item with `available_at = now + backoff`. Only
   the final outcome writes a receipt, which keeps
   `effect_receipts_one_known_outcome` intact. The operation ID never
   changes; the attempt number is passed to the provider.
5. **Backoff** is exponential from `retry_base_delay`, capped at
   `retry_max_delay`, with ±20 % jitter computed in the runtime (not the
   domain) and persisted in `available_at`. Rate limits and transient errors
   retry; `invalid_request` does not; unknown errors retry only for classes
   in point 3. `max_effect_attempts` bounds every effect.
6. **Heartbeat.** During a call, a goroutine renews the lease every
   `heartbeat_interval`; config requires three intervals per lease. It is
   joined before the receipt transaction. If renewal finds the lease gone, the
   call is cancelled and this worker records nothing; the attempt stays
   `started` for the next owner to judge.
7. **Activation takeover.** A worker can die after committing
   `agent.activated`. The projection remembers the activation's work item
   and fence; `Activate` from `running` is accepted only for the same item
   with a strictly higher fence. Stale activations (any other item) are
   dropped with the item completed and no events.
8. **Fault injection is a build tag.** `-tags faultinject` adds
   `ONG_FAULT_KILL_AT` (SIGKILL at a named barrier), a non-idempotent
   `test.remote_append` tool and its template. The runtime only sees a
   `Faults` interface that is nil in normal builds;
   `TestDefaultBinaryHasNoFaultHooks` checks the default binary has none of
   it.
9. **Schema upgrades are tested against real old data.**
   `testdata/migrations/v1_populated.sql` was produced by the M1 binary;
   `TestUpgradeFromV1Data` migrates it and requires replay to equal the
   stored projection for every agent, before and after running queued work.

10. **M1 agents stranded in `running`.** Migration 0002 backfills the
    activation lease from each running agent's last `agent.activated` event,
    so a step item left leased by a dead M1 process is taken over after the
    upgrade (`TestUpgradeFromV1Data` builds that case and fails without the
    backfill).

## Known limits (deviations)

- **Provider retry guidance is not honoured.** A `Retry-After` from a
  provider is ignored; backoff is always the configured exponential schedule.
  The scripted provider sends none. Revisit with the first real provider (M4).
- **A takeover uses a step.** `agent.activated` counts toward
  `max_steps_per_agent`, so a crash during an activation costs the agent
  one step of its budget.
- **Step items have no attempt bound.** A step whose handler fails
  deterministically (not a crash) is left leased, requeued when the lease
  expires, and retried every lease period forever, without corrupting state.
  A dead-letter state with an operator view is future work (M2-8 or later).
- **Cancel leaves in-flight items to the claimer.** `CancelAgentWork` closes
  queued steps and the items of effects it cancels. An item whose effect is
  already `dispatch_started` stays open, so the next claimer records the
  `unknown` receipt.

## Consequences

- A paused agent needs an operator (reconcile and resume, ADR 0007).
- Model retries can double-bill. Budgets arrive in M3 and will need to count
  abandoned attempts conservatively.
- The fault points are strings shared by the runtime and the tests; renaming
  one breaks the kill tests loudly, not silently.
