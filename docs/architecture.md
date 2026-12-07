# Architecture

ong is a modular monolith in Go: one module and two binaries. `ong-server` runs the HTTP API and a co-located worker; `ong` is the CLI. PostgreSQL is the single source of truth for state, the queue, leases, effects and the event stream. Artifact bytes live in a local content-addressed store.

```mermaid
flowchart TB
    CLI[ong CLI] -->|HTTP JSON + SSE| API[transport/httpapi]
    subgraph ong-server
      API --> Cmd[app/commands: CreateSwarm]
      API --> Q[read models]
      W[app/runtime Worker] --> J[app/journal.Commit]
      Cmd --> J
      J --> D[domain: Decide / Apply]
      W --> D
      W --> M[adapters/model/scripted]
      W --> T[adapters/tools: text.transform]
      T --> A[(adapters/artifactfs)]
    end
    Cmd --> PG[(PostgreSQL)]
    J --> PG
    W --> PG
    Q --> PG
```

## Packages and dependency rules

| Package | Role | May import |
|---|---|---|
| `internal/domain/{agent,effect,policy,swarm}` | Pure state machine and rules | Each other, standard library only (no I/O, clock, randomness or logging) |
| `internal/app/ports` | Interfaces: Store/Tx, ModelProvider, Tool, ArtifactStore, Clock, IDs | domain |
| `internal/app/journal` | Commit a decision inside a transaction | ports, domain |
| `internal/app/commands` | Transactional use cases (CreateSwarm) | journal, ports, domain |
| `internal/app/runtime` | Worker pools, activation, effect dispatch | journal, ports, domain |
| `internal/adapters/*` | postgres, artifactfs, model/scripted, tools | ports, domain |
| `internal/transport/httpapi` | HTTP and SSE; no business logic | app, ports, domain |
| `internal/host` | Composition root | everything |
| `internal/config` | Typed config and validation | domain/policy |

`internal/archtest` enforces the domain, app and transport rules with `go list`, so a violation fails `go test ./...`.

## Runtime model

- **Agents are rows, not goroutines.** The worker runs three bounded pools: `agent.step` (16), `model.invoke` (4) and `tool.invoke` (4). Each pool claims only as many items as it has free slots, using `FOR UPDATE SKIP LOCKED`. An agent that is waiting occupies no memory and no slot.
- **Activation** (an `agent.step` work item) runs in three short transactions. (1) Claim: lease plus fence. (2) Commit `agent.activated`, which moves the agent to `running` and records the item and fence; a reclaimed item with a higher fence takes the activation over after a crash. (3) Load the pending receipt outside any transaction, then commit `Decide(Step)`. That commit writes the events, any effect intents and their work items, and marks the step item done.
- **Effect dispatch** (a `model.invoke` or `tool.invoke` work item) runs in three steps. (1) Decide what the claim means (first try, reclaim after a crash, duplicate, cancelled agent; ADR 0006), then commit the attempt and `dispatch_started`. (2) Call the provider or tool with **no transaction open**, while a heartbeat renews the lease. (3) Commit the receipt, the artifact rows, the effect status, the agent's `*.completed` event and the next `agent.step` in one transaction, or schedule a retry with persisted backoff.
- **Recovery** is a reaper that requeues expired leases every `reaper_interval`. It decides nothing else; the next claimer does.
- **Polling** is the wake-up mechanism (250ms by default). `LISTEN/NOTIFY` may be added later as a hint, never as the source of truth.

```mermaid
sequenceDiagram
    participant S as step pool
    participant DB as PostgreSQL
    participant E as effect pool
    participant P as provider / tool
    S->>DB: claim agent.step (fence++)
    S->>DB: TX lock swarm, agent, lease; append agent.activated
    S->>DB: read pending receipt (no TX)
    S->>DB: TX Decide(Step): events + effect intent + work item; step done
    E->>DB: claim model.invoke / tool.invoke
    E->>DB: TX attempt + dispatch_started
    E->>P: invoke (no TX open)
    P-->>E: result / error
    E->>DB: TX receipt + artifacts + effect status + agent event + next agent.step; item done
```

## Locking and ordering

- **Lock order** in every transaction: swarm row, then agent row, then effect row, then work item (`CheckLease`). Every authoritative transaction locks the swarm row, which serializes commits per swarm (§21 accepts this for now). Contention would show up as one hot swarm.
- **Stream cursors** (`swarm_events.cursor`) come from `swarms.event_cursor`, incremented under the swarm row lock. A later transaction cannot obtain a higher cursor until the earlier one commits, so an SSE reader that polls `cursor > N` never skips a committed event.
- **Agent version** equals the sequence number of its last journal event. `UpdateAgent` is a compare-and-set on it.

## Data model (migrations 0001 and 0002)

`swarms`, `agents`, `agent_events` (append-only), `effect_intents`, `effect_attempts`, `effect_receipts` (append-only; one known outcome per effect), `artifacts` (unique per swarm and SHA-256), `work_items` (one active `agent.step` per agent, enforced by a partial unique index), `commands` (idempotency keys), `swarm_events` (append-only stream). Migration 0002 adds the `cancelled` swarm status, attempt outcomes, reconciliation receipts (`source`, `actor_id`, no attempt) and `agent_snapshots`. Tables for later milestones (budgets, joins, messages, approvals, workers) are not created yet.

Effect requests and small structured results (model actions, tool output JSON) are stored inline as bounded JSONB: 64 KiB for model output and 256 KiB for tool output. Content produced by tools goes to the artifact store; the database holds only its hash and metadata. See ADR 0005.

## Templates and fixtures

`scripted-single` is the only template. It creates one `worker` agent with the grant `text.transform` and the scripted provider. Fixtures are embedded in `internal/adapters/model/scripted/fixtures/`:

| Fixture | Path exercised |
|---|---|
| `scripted-single` | model → `text.transform` → model → completed |
| `ungranted-tool` | the model proposes an ungranted tool → `policy_denied` |
| `unproduced-artifact` | the model claims a result it never produced → `output_contract_violation` |
| `provider-error` | the provider rejects the request → `model_failed` |
| `slow-model` | the first call takes 5s; used for shutdown, heartbeat, cancel and residency tests |
| `transient-model` | the first turn fails twice with `transient`, then succeeds: retry with backoff |
| `rate-limited` | every attempt is rate limited: bounded retries end in `model_failed` |

The `faultinject` build adds the `fault-remote-append` template and fixture with the non-idempotent `test.remote_append` tool (tests only).
