# ADR 0001: Go modular monolith with a pure domain core

- Status: accepted
- Date: 2026-12-07

## Context
The specification confirms Go as the implementation language. It asks for a deterministic, replayable core, and it warns against microservices and frameworks.

## Decision
- One Go module (`github.com/phucledien/ong`) and Go 1.27.4, pinned in `go.mod`.
- A modular monolith: `internal/domain` (pure), `internal/app` (ports, use cases, runtime), `internal/adapters`, `internal/transport`, with `internal/host` as the composition root.
- The domain receives time and IDs through `agent.Env`. `Decide` proposes; `Apply` folds.
- Direct dependencies are kept to `pgx/v5` and `go.yaml.in/yaml/v3`; everything else is the standard library (`log/slog`, `net/http` routing).

## Alternatives
A Temporal-style framework, a workflow engine, or Rust. All were rejected for M0–M2 by the specification.

## Consequences
Go gives no sum types. Event payloads are distinct structs behind a `Payload` interface, decoded strictly and validated, and `checkInvariants` runs after every `Apply`.

## Validation
`internal/archtest` fails the build when the dependency rules are broken. Domain tests are pure and fast.
