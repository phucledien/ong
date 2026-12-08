package postgres

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/phucledien/ong/internal/app/ports"
	"github.com/phucledien/ong/internal/domain/agent"
)

// Read-model queries. Every public query is scoped by owner.

// Ready reports whether the database answers and the schema is current.
func (s *Store) Ready(ctx context.Context) error {
	v, err := SchemaVersion(ctx, s.pool)
	if err != nil {
		return err
	}
	if want := LatestVersion(); v != want {
		return fmt.Errorf("schema version %d, want %d: run migrations", v, want)
	}
	return nil
}

// ListSwarms returns an owner's swarms, newest first, after a cursor ID.
func (s *Store) ListSwarms(ctx context.Context, owner, after string, limit int) ([]ports.SwarmRecord, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+swarmColumns+` FROM swarms
		WHERE owner_id = $1 AND ($2 = '' OR id < $2) ORDER BY id DESC LIMIT $3`, owner, after, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (ports.SwarmRecord, error) { return scanSwarm(r) })
}

// GetSwarm returns one owned swarm.
func (s *Store) GetSwarm(ctx context.Context, owner, id string) (ports.SwarmRecord, error) {
	sw, err := scanSwarm(s.pool.QueryRow(ctx, `SELECT `+swarmColumns+` FROM swarms WHERE owner_id = $1 AND id = $2`, owner, id))
	return sw, notFound("swarm", id, err)
}

// ListAgents returns the agents of an owned swarm.
func (s *Store) ListAgents(ctx context.Context, owner, swarmID string) ([]agent.State, error) {
	rows, err := s.pool.Query(ctx, `SELECT a.state FROM agents a JOIN swarms s ON s.id = a.swarm_id
		WHERE s.owner_id = $1 AND a.swarm_id = $2 ORDER BY a.id`, owner, swarmID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (agent.State, error) {
		var raw []byte
		var st agent.State
		if err := r.Scan(&raw); err != nil {
			return st, err
		}
		return st, json.Unmarshal(raw, &st)
	})
}

// OwnedAgent returns an agent if its swarm belongs to owner.
func (s *Store) OwnedAgent(ctx context.Context, owner, agentID string) (agent.State, error) {
	var raw []byte
	err := s.pool.QueryRow(ctx, `SELECT a.state FROM agents a JOIN swarms s ON s.id = a.swarm_id
		WHERE s.owner_id = $1 AND a.id = $2`, owner, agentID).Scan(&raw)
	if err != nil {
		return agent.State{}, notFound("agent", agentID, err)
	}
	var st agent.State
	return st, json.Unmarshal(raw, &st)
}

// AgentEvents returns a page of an owned agent's journal after seq.
func (s *Store) AgentEvents(ctx context.Context, owner, agentID string, afterSeq int64, limit int) ([]ports.StoredEvent, error) {
	if _, err := s.OwnedAgent(ctx, owner, agentID); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT event_id, agent_id, seq, event_type, schema_version, payload,
		coalesce(command_id, ''), coalesce(causation_id, ''), occurred_at
		FROM agent_events WHERE agent_id = $1 AND seq > $2 ORDER BY seq LIMIT $3`, agentID, afterSeq, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (ports.StoredEvent, error) {
		var e ports.StoredEvent
		err := r.Scan(&e.EventID, &e.AgentID, &e.Seq, &e.Type, &e.SchemaVersion, &e.Payload, &e.CommandID, &e.CausationID, &e.OccurredAt)
		return e, err
	})
}

// Journal loads and decodes an agent's full journal for replay. It is an
// internal admin and test query, not scoped by owner.
func (s *Store) Journal(ctx context.Context, agentID string) ([]agent.Event, error) {
	return s.JournalAfter(ctx, agentID, 0)
}

// JournalAfter loads and decodes an agent's journal after seq.
func (s *Store) JournalAfter(ctx context.Context, agentID string, afterSeq int64) ([]agent.Event, error) {
	rows, err := s.pool.Query(ctx, `SELECT event_id, agent_id, seq, event_type, schema_version, payload,
		coalesce(command_id, ''), coalesce(causation_id, ''), occurred_at
		FROM agent_events WHERE agent_id = $1 AND seq > $2 ORDER BY seq`, agentID, afterSeq)
	if err != nil {
		return nil, err
	}
	stored, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (ports.StoredEvent, error) {
		var e ports.StoredEvent
		err := r.Scan(&e.EventID, &e.AgentID, &e.Seq, &e.Type, &e.SchemaVersion, &e.Payload, &e.CommandID, &e.CausationID, &e.OccurredAt)
		return e, err
	})
	if err != nil {
		return nil, err
	}
	out := make([]agent.Event, len(stored))
	for i, e := range stored {
		p, err := agent.DecodePayload(agent.EventType(e.Type), e.SchemaVersion, e.Payload)
		if err != nil {
			return nil, fmt.Errorf("agent %s seq %d: %w", agentID, e.Seq, err)
		}
		out[i] = agent.Event{ID: e.EventID, AgentID: agent.ID(e.AgentID), Seq: e.Seq, Type: agent.EventType(e.Type),
			SchemaVersion: e.SchemaVersion, CommandID: e.CommandID, CausationID: e.CausationID, OccurredAt: e.OccurredAt.UTC(), Payload: p}
	}
	return out, nil
}

// SwarmEventsAfter returns committed stream events after cursor.
func (s *Store) SwarmEventsAfter(ctx context.Context, owner, swarmID string, after int64, limit int) ([]ports.SwarmEvent, error) {
	rows, err := s.pool.Query(ctx, `SELECT e.swarm_id, e.cursor, e.event_type, e.aggregate_type, e.aggregate_id, e.payload, e.created_at
		FROM swarm_events e JOIN swarms s ON s.id = e.swarm_id
		WHERE s.owner_id = $1 AND e.swarm_id = $2 AND e.cursor > $3 ORDER BY e.cursor LIMIT $4`, owner, swarmID, after, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (ports.SwarmEvent, error) {
		var e ports.SwarmEvent
		err := r.Scan(&e.SwarmID, &e.Cursor, &e.Type, &e.AggregateType, &e.AggregateID, &e.Payload, &e.CreatedAt)
		return e, err
	})
}

// Artifact returns metadata of an artifact in an owned swarm.
func (s *Store) Artifact(ctx context.Context, owner, id string) (ports.ArtifactRecord, error) {
	var a ports.ArtifactRecord
	var producer *string
	err := s.pool.QueryRow(ctx, `SELECT a.id, a.swarm_id, a.sha256, a.size_bytes, a.media_type, a.storage_key, a.producer_effect_id, a.created_at
		FROM artifacts a JOIN swarms s ON s.id = a.swarm_id WHERE s.owner_id = $1 AND a.id = $2`, owner, id).
		Scan(&a.ID, &a.SwarmID, &a.SHA256, &a.Size, &a.MediaType, &a.StorageKey, &producer, &a.CreatedAt)
	if producer != nil {
		a.ProducerEffectID = *producer
	}
	return a, notFound("artifact", id, err)
}
