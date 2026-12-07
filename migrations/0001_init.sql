-- 0001_init: tables for the durable single-agent vertical slice (M1).
-- Only tables the current milestone uses are created; later milestones add
-- their own migrations.

CREATE FUNCTION ong_forbid_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  RAISE EXCEPTION '% is append-only', TG_TABLE_NAME;
END
$$;

CREATE TABLE swarms (
  id            text PRIMARY KEY,
  owner_id      text NOT NULL,
  goal          text NOT NULL,
  template      text NOT NULL,
  status        text NOT NULL CHECK (status IN ('running', 'completed', 'failed')),
  version       bigint NOT NULL CHECK (version > 0),
  policy        jsonb NOT NULL,
  inputs        jsonb NOT NULL,
  root_agent_id text NOT NULL,
  -- Per-swarm stream cursor, advanced under this row's lock so cursors are
  -- assigned in commit order (see docs/durability.md).
  event_cursor  bigint NOT NULL DEFAULT 0 CHECK (event_cursor >= 0),
  created_at    timestamptz NOT NULL,
  updated_at    timestamptz NOT NULL
);
CREATE INDEX swarms_owner_id_idx ON swarms (owner_id, id DESC);
CREATE INDEX swarms_owner_status_idx ON swarms (owner_id, status);

CREATE TABLE agents (
  id         text PRIMARY KEY,
  swarm_id   text NOT NULL REFERENCES swarms (id),
  parent_id  text,
  status     text NOT NULL CHECK (status IN ('created', 'ready', 'running', 'waiting_model', 'waiting_tool',
               'waiting_children', 'waiting_timer', 'waiting_approval', 'paused', 'completed', 'failed', 'cancelled')),
  -- version is the sequence number of the last applied journal event.
  version    bigint NOT NULL CHECK (version >= 0),
  state      jsonb NOT NULL,
  created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL,
  UNIQUE (swarm_id, id),
  FOREIGN KEY (swarm_id, parent_id) REFERENCES agents (swarm_id, id)
);
CREATE INDEX agents_swarm_status_idx ON agents (swarm_id, status);
CREATE INDEX agents_parent_idx ON agents (parent_id) WHERE parent_id IS NOT NULL;

ALTER TABLE swarms ADD CONSTRAINT swarms_root_agent_fk
  FOREIGN KEY (id, root_agent_id) REFERENCES agents (swarm_id, id) DEFERRABLE INITIALLY DEFERRED;

CREATE TABLE agent_events (
  agent_id       text NOT NULL REFERENCES agents (id),
  seq            bigint NOT NULL CHECK (seq > 0),
  event_id       text NOT NULL UNIQUE,
  event_type     text NOT NULL,
  schema_version int NOT NULL,
  payload        jsonb NOT NULL,
  command_id     text,
  causation_id   text,
  occurred_at    timestamptz NOT NULL,
  recorded_at    timestamptz NOT NULL DEFAULT clock_timestamp(),
  PRIMARY KEY (agent_id, seq)
);
CREATE TRIGGER agent_events_append_only BEFORE UPDATE OR DELETE ON agent_events
  FOR EACH ROW EXECUTE FUNCTION ong_forbid_mutation();

CREATE TABLE effect_intents (
  id           text PRIMARY KEY,
  operation_id text NOT NULL UNIQUE,
  swarm_id     text NOT NULL REFERENCES swarms (id),
  agent_id     text NOT NULL REFERENCES agents (id),
  kind         text NOT NULL CHECK (kind IN ('model.invoke', 'tool.invoke')),
  safety_class text NOT NULL CHECK (safety_class IN ('read_only', 'idempotent_write', 'queryable_write', 'non_idempotent_write', 'model')),
  status       text NOT NULL CHECK (status IN ('pending', 'dispatch_started', 'succeeded', 'definitely_failed', 'unknown', 'cancelled_before_dispatch')),
  request      jsonb NOT NULL,
  version      bigint NOT NULL CHECK (version > 0),
  created_at   timestamptz NOT NULL,
  updated_at   timestamptz NOT NULL
);
CREATE INDEX effect_intents_agent_idx ON effect_intents (agent_id);

CREATE TABLE effect_attempts (
  id          text PRIMARY KEY,
  effect_id   text NOT NULL REFERENCES effect_intents (id),
  attempt_no  int NOT NULL CHECK (attempt_no > 0),
  worker_id   text NOT NULL,
  fence       bigint NOT NULL,
  status      text NOT NULL CHECK (status IN ('started', 'finished')),
  started_at  timestamptz NOT NULL,
  finished_at timestamptz,
  UNIQUE (effect_id, attempt_no)
);

CREATE TABLE effect_receipts (
  id         text PRIMARY KEY,
  effect_id  text NOT NULL REFERENCES effect_intents (id),
  attempt_id text NOT NULL UNIQUE REFERENCES effect_attempts (id),
  outcome    text NOT NULL CHECK (outcome IN ('succeeded', 'definitely_failed', 'unknown')),
  error_code text,
  result     jsonb,
  usage      jsonb,
  created_at timestamptz NOT NULL
);
-- At most one authoritative (known) outcome per logical effect.
CREATE UNIQUE INDEX effect_receipts_one_known_outcome ON effect_receipts (effect_id) WHERE outcome <> 'unknown';
CREATE TRIGGER effect_receipts_append_only BEFORE UPDATE OR DELETE ON effect_receipts
  FOR EACH ROW EXECUTE FUNCTION ong_forbid_mutation();

CREATE TABLE artifacts (
  id                 text PRIMARY KEY,
  swarm_id           text NOT NULL REFERENCES swarms (id),
  sha256             text NOT NULL CHECK (sha256 ~ '^[0-9a-f]{64}$'),
  size_bytes         bigint NOT NULL CHECK (size_bytes >= 0),
  media_type         text NOT NULL,
  storage_key        text NOT NULL CHECK (storage_key ~ '^sha256/[0-9a-f]{2}/[0-9a-f]{64}$'),
  producer_effect_id text REFERENCES effect_intents (id),
  created_at         timestamptz NOT NULL,
  UNIQUE (swarm_id, sha256)
);

CREATE TABLE work_items (
  id           text PRIMARY KEY,
  logical_key  text NOT NULL UNIQUE,
  kind         text NOT NULL CHECK (kind IN ('agent.step', 'model.invoke', 'tool.invoke')),
  swarm_id     text NOT NULL REFERENCES swarms (id),
  agent_id     text REFERENCES agents (id),
  effect_id    text REFERENCES effect_intents (id),
  state        text NOT NULL CHECK (state IN ('ready', 'leased', 'done')),
  available_at timestamptz NOT NULL,
  priority     int NOT NULL DEFAULT 0,
  attempts     int NOT NULL DEFAULT 0 CHECK (attempts >= 0),
  lease_owner  text,
  lease_until  timestamptz,
  fence        bigint NOT NULL DEFAULT 0 CHECK (fence >= 0),
  created_at   timestamptz NOT NULL,
  updated_at   timestamptz NOT NULL,
  completed_at timestamptz,
  CHECK ((state = 'leased') = (lease_owner IS NOT NULL AND lease_until IS NOT NULL)),
  CHECK ((kind = 'agent.step') = (effect_id IS NULL))
);
CREATE INDEX work_items_ready_idx ON work_items (kind, priority DESC, available_at, id) WHERE state = 'ready';
CREATE INDEX work_items_leased_idx ON work_items (lease_until) WHERE state = 'leased';
-- At most one outstanding activation per agent.
CREATE UNIQUE INDEX work_items_one_active_step ON work_items (agent_id)
  WHERE kind = 'agent.step' AND state IN ('ready', 'leased');

CREATE TABLE commands (
  owner_id        text NOT NULL,
  idempotency_key text NOT NULL CHECK (length(idempotency_key) BETWEEN 1 AND 200),
  request_digest  text NOT NULL,
  swarm_id        text NOT NULL REFERENCES swarms (id) DEFERRABLE INITIALLY DEFERRED,
  created_at      timestamptz NOT NULL,
  PRIMARY KEY (owner_id, idempotency_key)
);

CREATE TABLE swarm_events (
  swarm_id       text NOT NULL REFERENCES swarms (id),
  cursor         bigint NOT NULL CHECK (cursor > 0),
  event_type     text NOT NULL,
  aggregate_type text NOT NULL,
  aggregate_id   text NOT NULL,
  payload        jsonb NOT NULL,
  created_at     timestamptz NOT NULL,
  PRIMARY KEY (swarm_id, cursor)
);
CREATE TRIGGER swarm_events_append_only BEFORE UPDATE OR DELETE ON swarm_events
  FOR EACH ROW EXECUTE FUNCTION ong_forbid_mutation();
