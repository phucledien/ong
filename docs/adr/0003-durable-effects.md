# ADR 0003: Durable effects with dispatch markers and immutable receipts

- Status: accepted
- Date: 2026-12-07

## Context
Model and tool calls are nondeterministic and may have side effects. Exactly-once execution against external systems cannot be guaranteed.

## Decision
- A decision commits an effect intent (stable `operation_id`) and its work item atomically with the agent's events.
- The dispatcher commits an attempt (new `attempt_id`, fence) and `dispatch_started` **before** invoking, with no transaction open during the call.
- The outcome is committed as an immutable receipt, together with the effect status, artifacts, the agent wake-up event and the next activation, in one transaction.
- Errors are classified as follows. `invalid_request`, `rate_limited` and `transient` give `definitely_failed`. Anything else gives `unknown`. An interruption during shutdown records nothing.
- An effect found in `dispatch_started` or `unknown` is never retried blindly.
- Each tool declares a side-effect class. `text.transform` is `idempotent_write` because its output is content-addressed.

## Alternatives
Calling providers inside the activation transaction (holds locks across I/O), or fire-and-forget goroutines (not durable).

## Consequences
Until M2 adds reconciliation and a reaper, a crash between the marker and the receipt leaves the effect stuck rather than duplicated. That is the safe failure mode. (M2 resolved this; see ADR 0006.)

## Validation
`TestScriptedAgentCompletes` checks that every effect has exactly one finished attempt and one receipt. The kill tests at each barrier are M2-3.
