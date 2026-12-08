# Security

Status of the specification's threat model (§11.3) as of M2. "Implemented" means code and a test exist. "Implemented, untested" is stated where it applies.

| Threat | Status |
|---|---|
| Unauthenticated access | **Implemented (optional).** With `ONG_API_TOKENS` set, `/v1/` requires a bearer token whose SHA-256 is compared in constant time against every configured digest; owners come from the token ([ADR 0007](adr/0007-controls-auth-and-artifact-access.md)). Malformed token config fails startup (`TestParseTokensRejectsMalformed`, `TestAPITokensFromEnvironmentOnly`). Without it, requests act as `owner_id`. Either way `config.Validate` refuses a non-loopback `http.addr`: there is no TLS or rate limiting. |
| Cross-owner data leakage | **Implemented** for every read endpoint. Each query joins through `swarms.owner_id`. `TestHTTPAPI` and `TestArtifactIsolation` (two token owners) check that another owner gets 404 on swarm, agents, artifact and cancel, and an empty list. |
| Privilege escalation through tool calls | **Implemented.** Grants come from the persisted agent policy (template), never from the model. The registry is deny-by-default. Grants and registration are checked in `Decide` (`TestStepFailures`, `TestFailurePaths`) and again at dispatch (`TestDispatchRechecksGrants`: grant revoked after the intent, so the tool never runs and the receipt is `policy_denied`). |
| Arbitrary shell, filesystem or network | **Not present.** The only tool is `text.transform` (pure string transform plus a content-addressed write). |
| Prompt injection through tool output | **Contained by design.** Tool output is untrusted data stored in receipts. A model's claim of success is checked against the output contract: the artifact must have been produced by this agent's own tool receipts. |
| Artifact path traversal | **Implemented.** Canonical hash keys only, symlink resolution with root containment, `O_NOFOLLOW` (`TestOpenRejectsTraversalAndSymlinks`). Downloads look up by ID scoped to the owner; storage keys never come from the request; the hash is verified before the first byte; responses are `octet-stream`, `nosniff`, `attachment` (`TestArtifactIsolation`, including a tampered blob). |
| Replayed commands | **Implemented.** Create: idempotency key plus request digest, scoped by owner. Cancel and resume are idempotent by state (ADR 0007). |
| Stale workers | **Implemented.** Fenced, lease-checked commits using database time; stale commits after a takeover are rejected (`TestExpiredLeaseRejectsStaleCommit`). |
| Forged receipts | **Implemented.** The receipt commit requires the matching effect, attempt, lease and fence. There is no external callback endpoint. |
| Unbounded input | Request bodies are limited to 1 MiB; goals to 4000 bytes; model output to 64 KiB; tool text to 64 KiB; tool output to 256 KiB; steps per agent (default 20). |
| Unbounded spawn or cost | Not applicable in M1 (one agent per swarm). Budgets and spawn limits arrive in M3. `max_cost_microusd` is stored, **not enforced**. |
| Secrets in logs or events | The database URL is logged with the password redacted. No secrets exist in events. API tokens are never stored; only their digests, from the environment, never logged. `.env` is git-ignored; `.env.example` holds placeholders. |
| Approval bypass | Not applicable yet. A tool that declares `RequiresApproval` is refused at dispatch with `approval_required` until approvals exist (M4). Implemented, untested: no registered tool requires approval. |

Not implemented: TLS, rate limiting, request audit log, secret store integration, token rotation without restart. The server must stay on loopback.

Fault injection (`-tags faultinject`) is test-only and absent from default builds (`TestDefaultBinaryHasNoFaultHooks`).
