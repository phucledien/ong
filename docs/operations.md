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
| `ONG_API_TOKENS` | `owner:sha256hex,...`; when set, `/v1/` needs a bearer token. Environment only. Generate with `ong token` |
| `ONG_SERVER` | CLI: server URL |
| `ONG_TOKEN` | CLI: bearer token |

Startup fails fast when validation fails. Examples: `heartbeat_interval` must be at most a third of `lease_duration`, `shutdown_grace` must be shorter than `lease_duration`, `retry_max_delay` must be at least `retry_base_delay`, `ONG_API_TOKENS` must parse, and the bind address must be loopback. It also fails if the schema is not at the latest migration (`--migrate` applies migrations at startup).

## Processes

- `ong-server` serves the API and runs the worker. `--no-worker` serves only the API. A separate worker binary is M2-8 (open); several `ong-server` processes against one database already share work safely (leases and fences).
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

- *Agent `paused` with an `unknown` effect*: a non-idempotent call may or may not have happened (a crash or an unclassified error). Check the external system, then `ong resume AGENT --effect EFFECT --outcome succeeded|definitely_failed [--result JSON] --note "how you know"`.
- *Work after a crash*: expired leases are requeued every `reaper_interval`; no manual step is needed.
- *`schema version N, want M`*: run `make migrate`.
- *`http.addr ... is not a loopback address`*: intended. Tokens exist, but there is no TLS or rate limiting.

See [durability.md](durability.md) for backup and restore.

## Controls

- `ong cancel SWARM_ID [--reason TEXT]`: cancels every live agent; calls already in flight finish and are recorded without waking the agent.
- `ong resume AGENT_ID --effect EFFECT_ID --outcome ...`: reconciles an unknown effect and resumes the agent.
