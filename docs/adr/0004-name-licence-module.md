# ADR 0004: Project name, binaries, module path and licence

- Status: accepted
- Date: 2026-12-07

## Context
The specification uses the working name `swarm` with binaries `swarm-server`, `swarm-worker` and `swarmctl`. It leaves the licence and module path open until publishing.

## Decision (by the owner, 2026-12-07)
- The project is named **ong** (Vietnamese "bee"; *đàn ong* is a swarm). The name is short and has no diacritics, so it is easy to type as a command.
- Repository: `github.com/phucledien/ong`, public. Module path: `github.com/phucledien/ong`.
- Binaries: `ong-server` (API plus co-located worker) and `ong` (CLI). A separate `ong-worker` binary arrives when separate worker processes do (M2+).
- Licence: Apache-2.0.
- The original handover specification is not published in the repository. The docs summarise what matters and cite its section numbers.

## Consequences
CLI commands read `ong demo`, `ong inspect` and so on. Environment variables use the `ONG_` prefix.
