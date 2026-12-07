-- 0002_recovery: M2 recovery and controls.

-- Swarms can be cancelled.
ALTER TABLE swarms DROP CONSTRAINT swarms_status_check;
ALTER TABLE swarms ADD CONSTRAINT swarms_status_check CHECK (status IN ('running', 'completed', 'failed', 'cancelled'));

-- Attempts record their own outcome so retries keep history without extra
-- receipts. An attempt abandoned by a dead worker is marked 'abandoned'.
ALTER TABLE effect_attempts DROP CONSTRAINT effect_attempts_status_check;
ALTER TABLE effect_attempts ADD CONSTRAINT effect_attempts_status_check CHECK (status IN ('started', 'finished', 'abandoned'));
ALTER TABLE effect_attempts
  ADD COLUMN outcome text CHECK (outcome IN ('succeeded', 'definitely_failed', 'unknown', 'retry_scheduled')),
  ADD COLUMN error_code text;

-- An operator's reconciliation of an unknown outcome is a receipt without an
-- attempt. The unknown receipt stays; the reconciliation is appended.
ALTER TABLE effect_receipts ALTER COLUMN attempt_id DROP NOT NULL;
ALTER TABLE effect_receipts
  ADD COLUMN source text NOT NULL DEFAULT 'dispatch' CHECK (source IN ('dispatch', 'reconciliation')),
  ADD COLUMN actor_id text;
ALTER TABLE effect_receipts ADD CONSTRAINT effect_receipts_source_attempt
  CHECK ((source = 'dispatch') = (attempt_id IS NOT NULL));

-- Periodic projection snapshots; replay starts from the latest one.
CREATE TABLE agent_snapshots (
  agent_id       text NOT NULL REFERENCES agents (id),
  seq            bigint NOT NULL CHECK (seq > 0),
  schema_version int NOT NULL,
  state          jsonb NOT NULL,
  created_at     timestamptz NOT NULL,
  PRIMARY KEY (agent_id, seq)
);

-- Agents left running by an M1 process that died mid-activation: record the
-- activation lease from their last agent.activated event, so the reclaimed
-- step item (same id, higher fence) can take the activation over.
UPDATE agents a
SET state = a.state || jsonb_build_object(
      'activation_work_item', e.payload->>'work_item_id',
      'activation_fence', (e.payload->>'fence')::bigint)
FROM (SELECT DISTINCT ON (agent_id) agent_id, payload
      FROM agent_events WHERE event_type = 'agent.activated'
      ORDER BY agent_id, seq DESC) e
WHERE e.agent_id = a.id AND a.status = 'running';
