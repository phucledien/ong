// Package postgres implements the storage ports with pgx and explicit SQL.
// Claim, lease and commit queries are written out here so their locking is
// inspectable. Lock order inside a transaction: swarm, agent, effect, work
// item.
package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/phucledien/ong/internal/app/ports"
	"github.com/phucledien/ong/internal/domain/agent"
	"github.com/phucledien/ong/internal/domain/effect"
	"github.com/phucledien/ong/internal/domain/swarm"
)

// Store implements ports.Store and the read-model queries.
type Store struct {
	pool *pgxpool.Pool
}

// Open connects to PostgreSQL and verifies the connection.
func Open(ctx context.Context, url string, maxConns int32) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	if maxConns > 0 {
		cfg.MaxConns = maxConns
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	return pool, nil
}

// New wraps a pool.
func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// Pool exposes the pool for tests and admin commands.
func (s *Store) Pool() *pgxpool.Pool { return s.pool }

type querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// WithTx runs fn in a READ COMMITTED transaction, committing on success.
func (s *Store) WithTx(ctx context.Context, fn func(context.Context, ports.Tx) error) error {
	return pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		return fn(ctx, &txn{q: tx})
	})
}

func notFound(what, id string, err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("%s %s: %w", what, id, ports.ErrNotFound)
	}
	return err
}

// ClaimWork leases up to req.Limit ready items with FOR UPDATE SKIP LOCKED,
// advancing each item's fence. Lease expiry uses database time.
func (s *Store) ClaimWork(ctx context.Context, req ports.ClaimRequest) ([]ports.Lease, error) {
	if req.Limit < 1 {
		return nil, nil
	}
	kinds := make([]string, len(req.Kinds))
	for i, k := range req.Kinds {
		kinds[i] = string(k)
	}
	rows, err := s.pool.Query(ctx, `
WITH candidates AS (
  SELECT id FROM work_items
  WHERE state = 'ready' AND available_at <= clock_timestamp() AND kind = ANY($1::text[])
  ORDER BY priority DESC, available_at, id
  FOR UPDATE SKIP LOCKED
  LIMIT $2
)
UPDATE work_items w
SET state = 'leased', lease_owner = $3,
    lease_until = clock_timestamp() + make_interval(secs => $4),
    fence = w.fence + 1, attempts = w.attempts + 1, updated_at = clock_timestamp()
FROM candidates c WHERE w.id = c.id
RETURNING w.id, w.kind, w.swarm_id, coalesce(w.agent_id, ''), coalesce(w.effect_id, ''), w.lease_owner, w.fence, w.attempts, w.lease_until`,
		kinds, req.Limit, req.Owner, req.LeaseDuration.Seconds())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (ports.Lease, error) {
		var l ports.Lease
		err := r.Scan(&l.WorkItemID, &l.Kind, &l.SwarmID, &l.AgentID, &l.EffectID, &l.Owner, &l.Fence, &l.Attempts, &l.LeaseUntil)
		return l, err
	})
}

// ExtendLease renews a live lease (database time).
func (s *Store) ExtendLease(ctx context.Context, l ports.Lease, d time.Duration) error {
	tag, err := s.pool.Exec(ctx, `UPDATE work_items SET lease_until = clock_timestamp() + make_interval(secs => $4), updated_at = clock_timestamp()
		WHERE id = $1 AND state = 'leased' AND lease_owner = $2 AND fence = $3 AND lease_until > clock_timestamp()`,
		l.WorkItemID, l.Owner, l.Fence, d.Seconds())
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("%w: cannot extend %s", ports.ErrStaleLease, l.WorkItemID)
	}
	return nil
}

// RequeueExpired returns expired leases to the ready state. The fence is not
// changed here; the next claim increments it, which invalidates the old owner.
func (s *Store) RequeueExpired(ctx context.Context, limit int) (int, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE work_items SET state = 'ready', lease_owner = NULL, lease_until = NULL,
		available_at = clock_timestamp(), updated_at = clock_timestamp()
		WHERE id IN (SELECT id FROM work_items WHERE state = 'leased' AND lease_until <= clock_timestamp()
		             ORDER BY lease_until LIMIT $1 FOR UPDATE SKIP LOCKED)`, limit)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

// Agent reads an agent projection without locking.
func (s *Store) Agent(ctx context.Context, id string) (agent.State, error) {
	return loadAgent(ctx, s.pool, id, false)
}

// Receipt reads one receipt.
func (s *Store) Receipt(ctx context.Context, id string) (ports.Receipt, error) {
	var r ports.Receipt
	var errCode, attempt, actor *string
	err := s.pool.QueryRow(ctx, `SELECT id, effect_id, attempt_id, source, actor_id, outcome, error_code, result, usage, created_at
		FROM effect_receipts WHERE id = $1`, id).
		Scan(&r.ID, &r.EffectID, &attempt, &r.Source, &actor, &r.Outcome, &errCode, &r.Result, &r.Usage, &r.CreatedAt)
	r.ErrorCode, r.AttemptID, r.ActorID = deref(errCode), deref(attempt), deref(actor)
	return r, notFound("receipt", id, err)
}

// Effect reads one effect without locking.
func (s *Store) Effect(ctx context.Context, id string) (ports.EffectRecord, error) {
	return loadEffect(ctx, s.pool, id, false)
}

func loadAgent(ctx context.Context, q querier, id string, lock bool) (agent.State, error) {
	sql := `SELECT state FROM agents WHERE id = $1`
	if lock {
		sql += ` FOR UPDATE`
	}
	var raw []byte
	if err := q.QueryRow(ctx, sql, id).Scan(&raw); err != nil {
		return agent.State{}, notFound("agent", id, err)
	}
	var st agent.State
	if err := json.Unmarshal(raw, &st); err != nil {
		return agent.State{}, fmt.Errorf("decode agent %s: %w", id, err)
	}
	return st, nil
}

func loadEffect(ctx context.Context, q querier, id string, lock bool) (ports.EffectRecord, error) {
	sql := `SELECT e.id, e.operation_id, e.swarm_id, e.agent_id, e.kind, e.safety_class, e.status, e.request, e.version,
		(SELECT count(*) FROM effect_attempts a WHERE a.effect_id = e.id)
		FROM effect_intents e WHERE e.id = $1`
	if lock {
		sql += ` FOR UPDATE OF e`
	}
	var e ports.EffectRecord
	err := q.QueryRow(ctx, sql, id).Scan(&e.ID, &e.OperationID, &e.SwarmID, &e.AgentID, &e.Kind, &e.SafetyClass,
		&e.Status, &e.Request, &e.Version, &e.Attempts)
	return e, notFound("effect", id, err)
}

func scanSwarm(row pgx.Row) (ports.SwarmRecord, error) {
	var s ports.SwarmRecord
	var policyRaw []byte
	err := row.Scan(&s.ID, &s.OwnerID, &s.Goal, &s.Template, &s.Status, &s.Version, &policyRaw, &s.Inputs,
		&s.RootAgentID, &s.EventCursor, &s.CreatedAt, &s.UpdatedAt)
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(policyRaw, &s.Policy)
}

const swarmColumns = `id, owner_id, goal, template, status, version, policy, inputs, root_agent_id, event_cursor, created_at, updated_at`

// txn implements ports.Tx.
type txn struct{ q querier }

func (t *txn) LockSwarm(ctx context.Context, id string) (ports.SwarmRecord, error) {
	s, err := scanSwarm(t.q.QueryRow(ctx, `SELECT `+swarmColumns+` FROM swarms WHERE id = $1 FOR UPDATE`, id))
	return s, notFound("swarm", id, err)
}

func (t *txn) LockAgent(ctx context.Context, id string) (agent.State, error) {
	return loadAgent(ctx, t.q, id, true)
}

func (t *txn) LockEffect(ctx context.Context, id string) (ports.EffectRecord, error) {
	return loadEffect(ctx, t.q, id, true)
}

func (t *txn) CheckLease(ctx context.Context, l ports.Lease) error {
	var state, owner string
	var fence int64
	var live bool
	err := t.q.QueryRow(ctx, `SELECT state, coalesce(lease_owner, ''), fence, coalesce(lease_until > clock_timestamp(), false)
		FROM work_items WHERE id = $1 FOR UPDATE`, l.WorkItemID).Scan(&state, &owner, &fence, &live)
	if err != nil {
		return notFound("work item", l.WorkItemID, err)
	}
	if state != "leased" || owner != l.Owner || fence != l.Fence || !live {
		return fmt.Errorf("%w: work item %s is %s by %q fence %d live=%v; caller holds fence %d",
			ports.ErrStaleLease, l.WorkItemID, state, owner, fence, live, l.Fence)
	}
	return nil
}

func (t *txn) CompleteWork(ctx context.Context, l ports.Lease) error {
	tag, err := t.q.Exec(ctx, `UPDATE work_items
		SET state = 'done', lease_owner = NULL, lease_until = NULL, completed_at = clock_timestamp(), updated_at = clock_timestamp()
		WHERE id = $1 AND state = 'leased' AND lease_owner = $2 AND fence = $3`, l.WorkItemID, l.Owner, l.Fence)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("%w: complete %s", ports.ErrStaleLease, l.WorkItemID)
	}
	return nil
}

func (t *txn) Enqueue(ctx context.Context, w ports.WorkItem, now time.Time) error {
	_, err := t.q.Exec(ctx, `INSERT INTO work_items
		(id, logical_key, kind, swarm_id, agent_id, effect_id, state, available_at, priority, created_at, updated_at)
		VALUES ($1, $2, $3, $4, nullif($5, ''), nullif($6, ''), 'ready', clock_timestamp(), $7, $8, $8)
		ON CONFLICT (logical_key) DO NOTHING`,
		w.ID, w.LogicalKey, w.Kind, w.SwarmID, w.AgentID, w.EffectID, w.Priority, now)
	return err
}

func (t *txn) ClaimIdempotencyKey(ctx context.Context, owner, key, digest, swarmID string) (string, bool, error) {
	var got string
	err := t.q.QueryRow(ctx, `INSERT INTO commands (owner_id, idempotency_key, request_digest, swarm_id, created_at)
		VALUES ($1, $2, $3, $4, clock_timestamp()) ON CONFLICT DO NOTHING RETURNING swarm_id`,
		owner, key, digest, swarmID).Scan(&got)
	if err == nil {
		return got, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", false, err
	}
	// The key exists. A concurrent inserter has committed by now: INSERT
	// waited on its unique-index entry before reporting the conflict.
	var existingDigest string
	if err := t.q.QueryRow(ctx, `SELECT request_digest, swarm_id FROM commands WHERE owner_id = $1 AND idempotency_key = $2`,
		owner, key).Scan(&existingDigest, &got); err != nil {
		return "", false, err
	}
	if existingDigest != digest {
		return got, false, fmt.Errorf("%w: key %q", ports.ErrIdempotencyConflict, key)
	}
	return got, false, nil
}

func (t *txn) InsertSwarm(ctx context.Context, s ports.SwarmRecord) error {
	pol, err := json.Marshal(s.Policy)
	if err != nil {
		return err
	}
	_, err = t.q.Exec(ctx, `INSERT INTO swarms (`+swarmColumns+`) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
		s.ID, s.OwnerID, s.Goal, s.Template, s.Status, s.Version, pol, s.Inputs, s.RootAgentID, s.EventCursor, s.CreatedAt, s.UpdatedAt)
	return err
}

func (t *txn) SetSwarmStatus(ctx context.Context, id string, status swarm.Status, now time.Time) error {
	_, err := t.q.Exec(ctx, `UPDATE swarms SET status = $2, version = version + 1, updated_at = $3 WHERE id = $1`, id, status, now)
	return err
}

func (t *txn) InsertAgent(ctx context.Context, s agent.State) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	var parent *string
	if s.ParentID != nil {
		p := string(*s.ParentID)
		parent = &p
	}
	_, err = t.q.Exec(ctx, `INSERT INTO agents (id, swarm_id, parent_id, status, version, state, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, s.ID, s.SwarmID, parent, s.Status, s.Version, raw, s.CreatedAt, s.UpdatedAt)
	return err
}

func (t *txn) UpdateAgent(ctx context.Context, s agent.State, prevVersion int64) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	tag, err := t.q.Exec(ctx, `UPDATE agents SET status = $2, version = $3, state = $4, updated_at = $5
		WHERE id = $1 AND version = $6`, s.ID, s.Status, s.Version, raw, s.UpdatedAt, prevVersion)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("%w: agent %s is not at version %d", ports.ErrVersionConflict, s.ID, prevVersion)
	}
	return nil
}

// advanceCursor reserves n stream cursors. The UPDATE takes the swarm row
// lock, so a later transaction for the same swarm cannot obtain a higher
// cursor until this one commits or rolls back.
func (t *txn) advanceCursor(ctx context.Context, swarmID string, n int) (int64, error) {
	var end int64
	err := t.q.QueryRow(ctx, `UPDATE swarms SET event_cursor = event_cursor + $2 WHERE id = $1 RETURNING event_cursor`,
		swarmID, n).Scan(&end)
	return end - int64(n) + 1, notFound("swarm", swarmID, err)
}

type agentStreamPayload struct {
	AgentID string          `json:"agent_id"`
	Seq     int64           `json:"seq"`
	EventID string          `json:"event_id"`
	Status  agent.Status    `json:"status"`
	Payload json.RawMessage `json:"payload"`
}

func (t *txn) AppendAgentEvents(ctx context.Context, swarmID string, entries []ports.JournalEntry) error {
	if len(entries) == 0 {
		return nil
	}
	cursor, err := t.advanceCursor(ctx, swarmID, len(entries))
	if err != nil {
		return err
	}
	for i, en := range entries {
		e := en.Event
		payload, err := agent.EncodePayload(e.Payload)
		if err != nil {
			return err
		}
		if _, err := t.q.Exec(ctx, `INSERT INTO agent_events
			(agent_id, seq, event_id, event_type, schema_version, payload, command_id, causation_id, occurred_at)
			VALUES ($1, $2, $3, $4, $5, $6, nullif($7, ''), nullif($8, ''), $9)`,
			e.AgentID, e.Seq, e.ID, e.Type, e.SchemaVersion, payload, e.CommandID, e.CausationID, e.OccurredAt); err != nil {
			return err
		}
		stream, _ := json.Marshal(agentStreamPayload{AgentID: string(e.AgentID), Seq: e.Seq, EventID: e.ID, Status: en.StatusAfter, Payload: payload})
		if _, err := t.q.Exec(ctx, `INSERT INTO swarm_events (swarm_id, cursor, event_type, aggregate_type, aggregate_id, payload, created_at)
			VALUES ($1, $2, $3, 'agent', $4, $5, $6)`, swarmID, cursor+int64(i), e.Type, e.AgentID, stream, e.OccurredAt); err != nil {
			return err
		}
	}
	return nil
}

func (t *txn) AppendSwarmEvent(ctx context.Context, e ports.SwarmEvent) error {
	cursor, err := t.advanceCursor(ctx, e.SwarmID, 1)
	if err != nil {
		return err
	}
	_, err = t.q.Exec(ctx, `INSERT INTO swarm_events (swarm_id, cursor, event_type, aggregate_type, aggregate_id, payload, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, e.SwarmID, cursor, e.Type, e.AggregateType, e.AggregateID, e.Payload, e.CreatedAt)
	return err
}

func (t *txn) InsertEffect(ctx context.Context, in effect.Intent, now time.Time) error {
	_, err := t.q.Exec(ctx, `INSERT INTO effect_intents
		(id, operation_id, swarm_id, agent_id, kind, safety_class, status, request, version, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, 'pending', $7, 1, $8, $8)`,
		in.ID, in.OperationID, in.SwarmID, in.AgentID, in.Kind, in.SafetyClass, in.Request, now)
	return err
}

func (t *txn) SetEffectStatus(ctx context.Context, id string, from, to effect.Status, now time.Time) error {
	if !effect.CanTransition(from, to) {
		return fmt.Errorf("effect %s: illegal transition %s -> %s", id, from, to)
	}
	tag, err := t.q.Exec(ctx, `UPDATE effect_intents SET status = $3, version = version + 1, updated_at = $4
		WHERE id = $1 AND status = $2`, id, from, to, now)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("%w: effect %s is not %s", ports.ErrVersionConflict, id, from)
	}
	return nil
}

func (t *txn) InsertAttempt(ctx context.Context, a ports.Attempt, now time.Time) error {
	_, err := t.q.Exec(ctx, `INSERT INTO effect_attempts (id, effect_id, attempt_no, worker_id, fence, status, started_at)
		VALUES ($1, $2, $3, $4, $5, 'started', $6)`, a.ID, a.EffectID, a.AttemptNo, a.WorkerID, a.Fence, now)
	return err
}

func (t *txn) LastAttempt(ctx context.Context, effectID string) (ports.Attempt, error) {
	var a ports.Attempt
	err := t.q.QueryRow(ctx, `SELECT id, effect_id, attempt_no, worker_id, fence, status FROM effect_attempts
		WHERE effect_id = $1 ORDER BY attempt_no DESC LIMIT 1`, effectID).Scan(&a.ID, &a.EffectID, &a.AttemptNo, &a.WorkerID, &a.Fence, &a.Status)
	return a, notFound("attempt of effect", effectID, err)
}

func (t *txn) FinishAttempt(ctx context.Context, id string, status ports.AttemptStatus, outcome, code string, now time.Time) error {
	if status == ports.AttemptStarted {
		return fmt.Errorf("attempt %s: finish needs a final status", id)
	}
	tag, err := t.q.Exec(ctx, `UPDATE effect_attempts SET status = $2, outcome = nullif($3, ''), error_code = nullif($4, ''), finished_at = $5
		WHERE id = $1 AND status = 'started'`, id, status, outcome, code, now)
	if err == nil && tag.RowsAffected() != 1 {
		err = fmt.Errorf("%w: attempt %s already finished", ports.ErrVersionConflict, id)
	}
	return err
}

func (t *txn) InsertReceipt(ctx context.Context, r ports.Receipt) error {
	if r.Source == "" {
		r.Source = ports.SourceDispatch
	}
	_, err := t.q.Exec(ctx, `INSERT INTO effect_receipts (id, effect_id, attempt_id, source, actor_id, outcome, error_code, result, usage, created_at)
		VALUES ($1, $2, nullif($3, ''), $4, nullif($5, ''), $6, nullif($7, ''), $8, $9, $10)`,
		r.ID, r.EffectID, r.AttemptID, r.Source, r.ActorID, r.Outcome, r.ErrorCode, nullJSON(r.Result), nullJSON(r.Usage), r.CreatedAt)
	return err
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func nullJSON(b json.RawMessage) any {
	if len(b) == 0 {
		return nil
	}
	return b
}

func (t *txn) InsertArtifact(ctx context.Context, a ports.ArtifactRecord) (string, error) {
	var id string
	err := t.q.QueryRow(ctx, `INSERT INTO artifacts (id, swarm_id, sha256, size_bytes, media_type, storage_key, producer_effect_id, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, nullif($7, ''), $8) ON CONFLICT (swarm_id, sha256) DO NOTHING RETURNING id`,
		a.ID, a.SwarmID, a.SHA256, a.Size, a.MediaType, a.StorageKey, a.ProducerEffectID, a.CreatedAt).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = t.q.QueryRow(ctx, `SELECT id FROM artifacts WHERE swarm_id = $1 AND sha256 = $2`, a.SwarmID, a.SHA256).Scan(&id)
	}
	return id, err
}

func (t *txn) RescheduleWork(ctx context.Context, l ports.Lease, delay time.Duration) error {
	tag, err := t.q.Exec(ctx, `UPDATE work_items SET state = 'ready', lease_owner = NULL, lease_until = NULL,
		available_at = clock_timestamp() + make_interval(secs => $4), updated_at = clock_timestamp()
		WHERE id = $1 AND state = 'leased' AND lease_owner = $2 AND fence = $3`, l.WorkItemID, l.Owner, l.Fence, delay.Seconds())
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("%w: reschedule %s", ports.ErrStaleLease, l.WorkItemID)
	}
	return nil
}

func (t *txn) SwarmAgents(ctx context.Context, swarmID string) ([]agent.State, error) {
	rows, err := t.q.Query(ctx, `SELECT state FROM agents WHERE swarm_id = $1 ORDER BY id FOR UPDATE`, swarmID)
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

func (t *txn) CancelAgentWork(ctx context.Context, agentID string, now time.Time) error {
	if _, err := t.q.Exec(ctx, `UPDATE effect_intents SET status = 'cancelled_before_dispatch', version = version + 1, updated_at = $2
		WHERE agent_id = $1 AND status = 'pending'`, agentID, now); err != nil {
		return err
	}
	// Close queued steps and the items of effects just cancelled. An item
	// whose effect is dispatch_started stays: the next claimer records its
	// uncertainty (ADR 0006).
	_, err := t.q.Exec(ctx, `UPDATE work_items SET state = 'done', completed_at = clock_timestamp(), updated_at = clock_timestamp()
		WHERE agent_id = $1 AND state = 'ready' AND (kind = 'agent.step' OR effect_id IN
		      (SELECT id FROM effect_intents WHERE agent_id = $1 AND status = 'cancelled_before_dispatch'))`, agentID)
	return err
}

func (t *txn) SaveSnapshot(ctx context.Context, s agent.State, now time.Time) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	_, err = t.q.Exec(ctx, `INSERT INTO agent_snapshots (agent_id, seq, schema_version, state, created_at)
		VALUES ($1, $2, $3, $4, $5) ON CONFLICT DO NOTHING`, s.ID, s.Version, agent.SchemaVersion, raw, now)
	return err
}

// LatestSnapshot returns the newest snapshot of an agent, if any.
func (s *Store) LatestSnapshot(ctx context.Context, agentID string) (agent.State, bool, error) {
	var raw []byte
	var version int
	err := s.pool.QueryRow(ctx, `SELECT schema_version, state FROM agent_snapshots WHERE agent_id = $1 ORDER BY seq DESC LIMIT 1`, agentID).Scan(&version, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return agent.State{}, false, nil
	}
	if err != nil {
		return agent.State{}, false, err
	}
	if version != agent.SchemaVersion {
		return agent.State{}, false, fmt.Errorf("%w: snapshot schema %d", agent.ErrUnsupportedSchema, version)
	}
	var st agent.State
	return st, true, json.Unmarshal(raw, &st)
}
