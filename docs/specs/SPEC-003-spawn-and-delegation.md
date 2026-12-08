# SPEC-003: Child spawn, limits and delegation

Status: draft (owner review)
Milestone: M3
Lane: full
Depends on: SPEC-001, SPEC-002

## Problem

Agents cannot create other agents. `max_agents`, `max_depth` and `max_total_steps` are stored but not enforced across agents.

## Source of truth

Handover §6.3, §11.1 (limits count admitted agents, not active ones), §11.3 (privilege escalation via spawn), §20.1. SPEC-001, SPEC-002.

## Pinned contract

- New tool-like model action `agent.spawn` (a step decision, not an external effect) with role, goal, input artifact refs, grants and a budget block (`max_steps`, `max_cost_microusd`, `max_children`).
- One transaction, under the swarm row lock, validates and reserves: total admitted agents < `max_agents`; child depth ≤ `max_depth`; parent's `max_children`; child steps fit `max_total_steps`; child grants ⊆ parent's **delegable** grants; child budget reserved from the parent's (SPEC-002). Then it creates the child agent and its task, appends the parent event and enqueues the child's first step.
- Any failed check rejects the whole spawn; the parent sees a typed refusal (`spawn_denied` with the reason) as the action's result. Nothing partial is committed.
- Grants gain a "delegable" marker. Supervisor-only actions (cancel, resume, spawn beyond own depth) cannot be granted by a model.
- Step counting is swarm-wide: the total of all agents' steps is checked against `max_total_steps` at activation.

## Out of scope

Waiting for children (SPEC-004), messages (SPEC-005), cancellation of descendants (SPEC-008).

## Must not change

The spawn is a decision inside a step transaction, not an effect: no effect row, no receipt.

## Verification

- `TestConcurrentSpawnLimit`: two concurrent spawns race for the last slot; exactly one is accepted.
- `TestDelegationCannotEscalate`: a child asking for a non-delegable or ungranted tool is refused atomically (no agent, no task, no budget hold).
- Depth and total-steps limit tests.
- Replay equals projection for parent and child.
- Negative control: drop the swarm lock from spawn and `TestConcurrentSpawnLimit` must fail.

## Open questions

1. How does a scripted fixture express a spawn? Proposed: a model turn returns a structured `spawn` action (like a tool call) that the domain turns into the command.
2. Can a child spawn grandchildren in M3, or is depth fixed at 2 for now? Proposed: allow, bounded by `max_depth`.
