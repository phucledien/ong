# AGENTS.md

Rules for coding agents working on ong. Read [docs/architecture.md](docs/architecture.md) before changing code. Read [PLAN.md](PLAN.md) before starting a milestone ticket.

## Ground rules

- **Correctness and recoverability come first.** Then isolation and control, then observability, then developer experience, then throughput.
- **Specs before code.** Implement only against a spec in `docs/specs/` whose status is `approved` by the owner. A PR cites its spec and does not widen it; a needed change goes into the spec first.
- **Work in milestone order.** Do not build features from a later milestone. If a ticket needs one, write an ADR first.
- **No fake success.** Do not add placeholder security checks or stubs that return success. Never report a feature or benchmark you have not run. If something is not implemented, say so in the code path, the API docs and PLAN.md.
- **Record deviations.** A change that departs from the architecture gets an ADR in `docs/adr/` (context, decision, alternatives, consequences, validation).

## Architecture rules (enforced by `internal/archtest`)

- `internal/domain/...` is pure. It must not import database, HTTP, filesystem, OS, process, logging, randomness or clock APIs. Time and IDs arrive through `agent.Env`.
- `internal/app/...` depends on `internal/app/ports`, never on adapters, transport, host or config.
- `internal/transport/...` must not import adapters.
- Only `internal/host` wires concrete adapters. No global registries, no `init()` side effects.

## Durability rules

- Never hold a database transaction open across a model call, a tool call or other network I/O.
- Every authoritative commit takes locks in the order **swarm → agent → effect → work item**. It checks the lease (owner, fence, and expiry by database time) and the aggregate version.
- The decision, its events, effect intents and work items, and the work-item completion commit in **one** transaction (see `internal/app/journal`).
- Use database time (`clock_timestamp()`) for leases. Use the injected clock for domain timestamps.
- Never retry an effect in `dispatch_started` or `unknown` blindly. Only `beginDispatch` decides a reclaim, by safety class (ADR 0006).
- Migrations are append-only. Never edit an applied file: the runner checks checksums. Add `NNNN_name.sql` instead. A schema change must keep `TestUpgradeFromV1Data` green.
- Fault hooks live only behind `-tags faultinject` (`internal/host/faultinject.go`); the runtime sees a nil `Faults` interface in normal builds.

## Code conventions

- JSON and SQL use snake_case. Event names are dot-separated past tense (`tool.completed`). Commands are imperative. Error codes are stable lower snake_case.
- Wrap errors with context and keep the typed cause (`errors.Is/As`). Do not panic on user or provider errors.
- Use bounded worker pools only. Every goroutine ends on shutdown.
- Do not log secrets or whole prompts. Redact database URLs.

## Before you hand back

```bash
make check && make test-integration && make test-e2e
```

Integration and e2e tests need `make db-up` and a `.env` (copy `.env.example`). If you skip a suite, say which one and why. Update `docs/test-report.md` when the results change materially.
