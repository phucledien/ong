# Operations

## Configuration

Precedence: built-in defaults < YAML file (`--config` or `ONG_CONFIG`; unknown keys are rejected) < environment < flags. See `config/local.example.yaml` for every key and its default.

| Env | Meaning |
|---|---|
| `ONG_DATABASE_URL` | PostgreSQL URL (required) |
| `ONG_HTTP_ADDR` | listen address; must be loopback |
| `ONG_ARTIFACT_DIR` | artifact root (default `./data/artifacts`) |
| `ONG_OWNER_ID` | owner all requests act as (default `local`) |
| `ONG_LOG_LEVEL`, `ONG_LOG_FORMAT` | `debug`/`info`/`warn`/`error`; `text`/`json` |
| `ONG_WORKER_ENABLED` | run the co-located worker (default true) |
| `ONG_SERVER` | CLI: server URL |

Startup fails fast when validation fails. Examples: `effect_timeout` must be at least 5s shorter than `lease_duration` (there is no heartbeat until M2), `shutdown_grace` must be shorter than `lease_duration`, and the bind address must be loopback. It also fails if the schema is not at the latest migration (`--migrate` applies migrations at startup).

## Processes

- `ong-server` serves the API and runs the worker. `--no-worker` serves only the API. Separate worker processes are M2+.
- `GET /healthz` is liveness. `GET /readyz` checks the database and that the schema version equals the embedded latest migration.

## Shutdown

On SIGINT or SIGTERM the server:

1. Stops accepting connections and ends open SSE streams.
2. Stops claiming work.
3. Lets in-flight handlers finish for up to `shutdown_grace` (15s).
4. Then cancels them, leaving their effects durable in `dispatch_started`.
5. Closes the database pool last.

Unfinished work is never marked successful.

## Database

- `make db-up` starts PostgreSQL 18.7 (pinned digest) on `127.0.0.1:54329`. On first start it creates the databases `ong` and `ong_test`.
- `make migrate` (`ong migrate`) applies embedded migrations under an advisory lock and records their checksums. Editing an applied migration makes the next run fail.
- `make db-reset` is destructive: it asks for confirmation, then deletes the volume.

## Troubleshooting

- *Agent stuck in `running` or an effect stuck in `dispatch_started`*: a process died mid-step. M1 has no reaper. Inspect `work_items WHERE state = 'leased'`. Recovery tooling is M2-1/M2-2.
- *`schema version N, want M`*: run `make migrate`.
- *`http.addr ... is not a loopback address`*: intended. The API has no auth yet.

See [durability.md](durability.md) for backup and restore.
