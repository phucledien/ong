# ong

**ong** (Vietnamese for *bee*; a swarm is *đàn ong*) is a durable, model-independent runtime for orchestrating lightweight AI agents. An agent is a durable record, not a process. A shared runtime activates it when work is ready, persists every transition, dispatches model and tool effects separately, and releases it while it waits. The runtime, not the model, owns permissions, scheduling, limits and completion.

> **Status: early scaffold.** Milestones **M0** (foundation), **M1** (durable single-agent vertical slice) and **M2** (recovery and controls) are implemented and tested against a real PostgreSQL, including real process-kill tests. Budgets, multi-agent swarms, a dashboard and real model providers are **not implemented yet**. See [PLAN.md](PLAN.md).

## What works today

- A pure, event-sourced agent state machine (`Decide` / `Apply`) with replay that reproduces the stored projection exactly.
- PostgreSQL-backed work queue (`FOR UPDATE SKIP LOCKED`) with leases and fences. Every commit checks lease ownership, fence, expiry (by database time) and aggregate version.
- Durable effects: the intent and the work item are written in the same transaction as the decision. The dispatch-started marker and attempt are committed before the call, and the receipt, wake-up and journal are committed in a single transaction after it. No transaction stays open across a model or tool call.
- A deterministic **scripted** model provider and a safe `text.transform` tool that writes content-addressed artifacts.
- Crash recovery: a lease reaper, heartbeats during long calls, activation takeover, and a per-safety-class reclaim policy. An uncertain non-idempotent write is never repeated: the agent pauses until an operator reconciles it. Safe effects retry with persisted backoff.
- Cancel and resume, bearer-token authentication (optional on loopback), owner-scoped artifact download with hash verification, and projection snapshots.
- HTTP API with idempotent create, owner-scoped reads and a resumable SSE stream.
- A CLI with `demo`, `create`, `list`, `inspect`, `events`, `cancel`, `resume`, `token` and `migrate`.

No API key, LLM or network access is needed. The test suite uses the scripted model.

## Quick start

Requires Go 1.27+ and Docker (or any PostgreSQL 18 you point `ONG_DATABASE_URL` at).

```bash
cp .env.example .env          # then change ONG_PG_PASSWORD (and the two URLs)
make db-up                    # PostgreSQL 18 on 127.0.0.1:54329
make migrate
make run                      # ong-server on 127.0.0.1:8080 with a co-located worker

# in another terminal
go run ./cmd/ong demo --fixture scripted-single
go run ./cmd/ong list
go run ./cmd/ong inspect <swarm-id>
go run ./cmd/ong events <swarm-id>
```

`ong demo` creates a swarm whose single agent asks the scripted model what to do. The model proposes `text.transform`, the tool writes an artifact, and the model completes with that artifact as its result. You watch the persisted events stream in, then see the accepted result and the agent's full journal. Stop the server, start it again, and `ong inspect` returns the same result.

### Authentication (optional)

Without `ONG_API_TOKENS` the server runs as `owner_id` with no tokens, on loopback only. To require tokens:

```bash
go run ./cmd/ong token --owner local   # prints ONG_TOKEN=... and ONG_API_TOKENS=local:<sha256>
# give ONG_API_TOKENS to ong-server and ONG_TOKEN to the CLI
```

The server stores only digests. The API still binds loopback only: there is no TLS or rate limiting yet.

## Checks

```bash
make check             # gofmt, go vet, go test -race (DB tests skip without ONG_TEST_DATABASE_URL)
make test-integration  # real PostgreSQL: lifecycle, replay, recovery, cancel, auth, HTTP + SSE
make test-e2e          # real binaries: restart, plus SIGKILL at protocol barriers (-tags faultinject)
```

The latest results are in [docs/test-report.md](docs/test-report.md).

## Layout

```text
cmd/ong-server      HTTP API + co-located worker
cmd/ong             CLI (HTTP client; migrate is the only direct-DB command)
internal/domain     pure state machine: agent, effect, policy, swarm
internal/app        ports, transactional commands, journal commit, runtime worker
internal/adapters   postgres, artifactfs, model/scripted, tools
internal/transport  httpapi (JSON + SSE)
internal/host       composition root
migrations          ordered SQL, embedded and checksummed
api/openapi.yaml    HTTP contract
tests/              integration (real DB) and e2e (real binaries)
```

## Documentation

- [Architecture](docs/architecture.md): components, package rules, lock order, data flow.
- [State machine](docs/state-machine.md): agent and effect states, events, invariants.
- [Durability](docs/durability.md): commit and dispatch protocols, the recovery matrix and what M1 does at each crash point.
- [Security](docs/security.md): threat model status.
- [Operations](docs/operations.md): configuration, shutdown, backup and restore.
- [ADRs](docs/adr/) record decisions and deviations from the original specification.
- [PLAN.md](PLAN.md): milestones and the next tickets.
- [AGENTS.md](AGENTS.md): rules for coding agents working in this repo.

## Licence

Copyright 2026 Oliver Le. Licensed under the [Apache License 2.0](LICENSE).
