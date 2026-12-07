# State machine

Source: `internal/domain/agent` and `internal/domain/effect`. Everything here is pure Go and covered by table-driven tests.

## Agent states

All twelve states from the specification exist. `CanTransition` encodes the full diagram, and every non-terminal state may also move to `cancelled`. M1 produces only the transitions marked ✅. The others are allowed by the table but have no command yet.

| From → To | Trigger (event) | M1 |
|---|---|---|
| (none) → created | `agent.created` | ✅ |
| created → ready | `agent.scheduled` | ✅ |
| ready → running | `agent.activated` (lease claimed) | ✅ |
| running → waiting_model | `model.requested` | ✅ |
| running → waiting_tool | `tool.requested` | ✅ |
| waiting_model → ready | `model.completed` (any outcome) | ✅ |
| waiting_tool → ready | `tool.completed` (succeeded or definitely_failed) | ✅ |
| waiting_tool → paused | `tool.outcome_unknown` | ✅ |
| running → completed | `agent.completed` | ✅ |
| running → failed | `agent.failed` | ✅ |
| running → ready, waiting_children/timer/approval, paused → ready, * → cancelled | yield, joins, timers, approvals, resume, cancel | M2–M4 |

Terminal states (`completed`, `failed`, `cancelled`) accept nothing: `Decide` returns `ErrTerminal`, and the dispatcher keeps a late receipt without waking the agent.

## Commands

| Command | Allowed in | Produces |
|---|---|---|
| `Create` | no state yet | `agent.created`, `agent.scheduled` |
| `Activate{work_item, fence}` | ready | `agent.activated` |
| `Step{input_receipt, model_output, tools}` | running | one of: `model.requested` + model intent, `tool.requested` + tool intent, `agent.completed`, `agent.failed` |
| `RecordReceipt{kind, effect, receipt, outcome, artifacts}` | waiting for exactly that effect | `model.completed`, `tool.completed`, or `tool.outcome_unknown` |

`Step` decides from the pending input:

1. First activation (no input, zero model turns): request model turn 1.
2. Tool receipt `succeeded`: request the next model turn. Any other outcome fails the agent with `tool_failed`.
3. Model receipt `succeeded`: parse the output strictly as a `ModelAction`.
   - `tool_call`: the tool must be granted (`policy_denied` otherwise) and registered (`unknown_tool` otherwise). Requests the tool.
   - `final`: `summary` must be 1–4096 bytes, and `artifact_id` must be an artifact one of **this agent's** tools produced (`output_contract_violation` otherwise). Completes the agent.
   - `fail`: fails the agent with `model_reported_failure`.
   - Unparseable or unknown fields: `invalid_model_output`.
4. Model receipt not `succeeded`: `model_failed`.
5. If `steps > max_steps`: `step_limit_exceeded`, checked before anything else.

The model proposes actions; it never supplies grants. Grants come from the persisted agent policy, and the dispatcher checks them again at dispatch time.

## Invariants (checked after every `Apply`)

- `completed` has a non-empty `result_ref`.
- Terminal states have no wait condition.
- `waiting_model` and `waiting_tool` each point at an effect of the matching kind. Non-waiting states have none.
- Event `seq` is exactly `version + 1` and the agent ID matches. The first event is `agent.created`.
- A receipt event must match the awaited effect ID and kind.
- Model turns increase by exactly one.

`Decide` folds its own proposal through `Apply` before returning, so an invalid decision never reaches storage.

## Replay

`Replay(events)` folds `Apply` from the empty state. Stored payloads are decoded strictly: unknown event types, schema versions and fields are rejected with `ErrUnsupportedSchema` or `ErrValidation` rather than ignored. The integration test `TestReplayMatchesProjection` replays the journal read from PostgreSQL for four fixtures and compares it byte for byte (as JSON) with the stored projection.

## Effects

```text
pending ──► dispatch_started ──► succeeded
   │               ├──────────► definitely_failed
   │               └──────────► unknown ──► succeeded | definitely_failed   (operator reconciliation: POST /v1/agents/{id}/resume)
   └──► cancelled_before_dispatch
```

`operation_id` is stable per logical effect (`<agent>:model:<turn>`, `<agent>:tool:<n>`). Each dispatch gets a new `attempt_id`. Receipts are immutable; a partial unique index allows at most one known outcome per effect.

Provider and tool errors are classified as follows. `invalid_request`, `rate_limited` and `transient` mean "not executed" and give `definitely_failed`. Everything else, including timeouts and unclassified errors, gives `unknown`. An interruption during shutdown records **no** receipt: the effect stays `dispatch_started` for M2 reconciliation.

## Event catalogue (schema version 1)

`agent.created`, `agent.scheduled`, `agent.activated`, `model.requested`, `model.completed`, `tool.requested`, `tool.completed`, `tool.outcome_unknown`, `agent.completed`, `agent.failed`. Swarm-level stream events: `swarm.created`, `swarm.completed`, `swarm.failed`.
