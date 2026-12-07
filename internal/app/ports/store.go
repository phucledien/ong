package ports

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/phucledien/ong/internal/domain/agent"
	"github.com/phucledien/ong/internal/domain/effect"
	"github.com/phucledien/ong/internal/domain/policy"
	"github.com/phucledien/ong/internal/domain/swarm"
)

// Storage errors. Adapters wrap them; callers match with errors.Is.
var (
	ErrNotFound            = errors.New("not found")
	ErrStaleLease          = errors.New("lease is stale")
	ErrVersionConflict     = errors.New("version conflict")
	ErrIdempotencyConflict = errors.New("idempotency key reused with a different request")
)

// WorkKind is the kind of a queued work item.
type WorkKind string

const (
	WorkAgentStep   WorkKind = "agent.step"
	WorkModelInvoke WorkKind = "model.invoke"
	WorkToolInvoke  WorkKind = "tool.invoke"
)

// WorkItem is a unit of dispatch to enqueue.
type WorkItem struct {
	ID         string
	LogicalKey string
	Kind       WorkKind
	SwarmID    string
	AgentID    string
	EffectID   string
	Priority   int
}

// Lease is a claimed work item. Fence increases on every claim, so a commit
// carrying an old fence is rejected.
type Lease struct {
	WorkItemID string
	Kind       WorkKind
	SwarmID    string
	AgentID    string
	EffectID   string
	Owner      string
	Fence      int64
	Attempts   int
	LeaseUntil time.Time
}

// ClaimRequest asks for up to Limit ready items of the given kinds.
type ClaimRequest struct {
	Kinds         []WorkKind
	Owner         string
	Limit         int
	LeaseDuration time.Duration
}

// SwarmRecord is the swarm projection.
type SwarmRecord struct {
	ID          string
	OwnerID     string
	Goal        string
	Template    string
	Status      swarm.Status
	Version     int64
	Policy      policy.SwarmLimits
	Inputs      json.RawMessage
	RootAgentID string
	EventCursor int64
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// EffectRecord is a persisted effect intent with its dispatch status.
type EffectRecord struct {
	effect.Intent
	Status   effect.Status
	Version  int64
	Attempts int
}

// Attempt is one dispatch of an effect.
type Attempt struct {
	ID        string
	EffectID  string
	AttemptNo int
	WorkerID  string
	Fence     int64
}

// Receipt is the immutable recorded outcome of one attempt.
type Receipt struct {
	ID        string
	EffectID  string
	AttemptID string
	Outcome   effect.Outcome
	ErrorCode string
	Result    json.RawMessage
	Usage     json.RawMessage
	CreatedAt time.Time
}

// ArtifactRecord is artifact metadata; the bytes live in the ArtifactStore.
type ArtifactRecord struct {
	ID               string
	SwarmID          string
	SHA256           string
	Size             int64
	MediaType        string
	StorageKey       string
	ProducerEffectID string
	CreatedAt        time.Time
}

// JournalEntry is an agent event with the agent status right after it.
type JournalEntry struct {
	Event       agent.Event
	StatusAfter agent.Status
}

// StoredEvent is an agent journal row as stored, payload still encoded.
type StoredEvent struct {
	EventID       string
	AgentID       string
	Seq           int64
	Type          string
	SchemaVersion int
	Payload       json.RawMessage
	CommandID     string
	CausationID   string
	OccurredAt    time.Time
}

// SwarmEvent is one entry of a swarm's ordered, resumable event stream.
type SwarmEvent struct {
	SwarmID       string
	Cursor        int64
	Type          string
	AggregateType string
	AggregateID   string
	Payload       json.RawMessage
	CreatedAt     time.Time
}

// Store is the transactional persistence port. Transaction boundaries belong
// to application services, through WithTx.
type Store interface {
	WithTx(ctx context.Context, fn func(ctx context.Context, tx Tx) error) error
	ClaimWork(ctx context.Context, req ClaimRequest) ([]Lease, error)
	Agent(ctx context.Context, id string) (agent.State, error)
	Receipt(ctx context.Context, id string) (Receipt, error)
	Effect(ctx context.Context, id string) (EffectRecord, error)
}

// Tx is one database transaction. Lock order is swarm, agent, effect, work
// item; every use case takes the locks it needs in that order.
type Tx interface {
	LockSwarm(ctx context.Context, id string) (SwarmRecord, error)
	LockAgent(ctx context.Context, id string) (agent.State, error)
	LockEffect(ctx context.Context, id string) (EffectRecord, error)
	// CheckLease locks the work item and fails with ErrStaleLease unless it
	// is still leased to the same owner and fence and the lease has not
	// expired by database time.
	CheckLease(ctx context.Context, l Lease) error

	// ClaimIdempotencyKey records (owner, key) -> swarmID. If the key exists,
	// it returns the existing swarm ID and created=false, or
	// ErrIdempotencyConflict when the digests differ.
	ClaimIdempotencyKey(ctx context.Context, owner, key, digest, swarmID string) (existing string, created bool, err error)
	InsertSwarm(ctx context.Context, s SwarmRecord) error
	SetSwarmStatus(ctx context.Context, id string, status swarm.Status, now time.Time) error
	InsertAgent(ctx context.Context, s agent.State) error
	UpdateAgent(ctx context.Context, s agent.State, prevVersion int64) error
	AppendAgentEvents(ctx context.Context, swarmID string, entries []JournalEntry) error
	AppendSwarmEvent(ctx context.Context, e SwarmEvent) error

	InsertEffect(ctx context.Context, in effect.Intent, now time.Time) error
	SetEffectStatus(ctx context.Context, id string, from, to effect.Status, now time.Time) error
	InsertAttempt(ctx context.Context, a Attempt, now time.Time) error
	FinishAttempt(ctx context.Context, id string, now time.Time) error
	InsertReceipt(ctx context.Context, r Receipt) error
	// InsertArtifact returns the ID of the swarm's artifact with this hash,
	// reusing an existing row when the content is already known.
	InsertArtifact(ctx context.Context, a ArtifactRecord) (string, error)

	Enqueue(ctx context.Context, w WorkItem, now time.Time) error
	CompleteWork(ctx context.Context, l Lease) error
}
