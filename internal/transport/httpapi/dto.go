package httpapi

import (
	"encoding/json"
	"time"

	"github.com/phucledien/ong/internal/app/ports"
	"github.com/phucledien/ong/internal/domain/policy"
)

// SwarmDTO is the public swarm representation.
type SwarmDTO struct {
	ID          string             `json:"id"`
	Goal        string             `json:"goal"`
	Template    string             `json:"template"`
	Status      string             `json:"status"`
	Version     int64              `json:"version"`
	Policy      policy.SwarmLimits `json:"policy"`
	Inputs      json.RawMessage    `json:"inputs"`
	RootAgentID string             `json:"root_agent_id"`
	EventCursor int64              `json:"event_cursor"`
	CreatedAt   time.Time          `json:"created_at"`
	UpdatedAt   time.Time          `json:"updated_at"`
	Result      *ResultDTO         `json:"result,omitempty"`
	Failure     *FailureDTO        `json:"failure,omitempty"`
}

// ResultDTO is the accepted result of a completed swarm.
type ResultDTO struct {
	AgentID  string      `json:"agent_id"`
	Summary  string      `json:"summary"`
	Artifact ArtifactDTO `json:"artifact"`
}

// ArtifactDTO is artifact metadata. Content download is an M2 endpoint.
type ArtifactDTO struct {
	ID        string    `json:"id"`
	SHA256    string    `json:"sha256"`
	SizeBytes int64     `json:"size_bytes"`
	MediaType string    `json:"media_type"`
	CreatedAt time.Time `json:"created_at"`
}

// FailureDTO explains a failed or paused swarm.
type FailureDTO struct {
	AgentID string `json:"agent_id"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// EventDTO is one journal event.
type EventDTO struct {
	EventID       string          `json:"event_id"`
	AgentID       string          `json:"agent_id"`
	Seq           int64           `json:"seq"`
	Type          string          `json:"type"`
	SchemaVersion int             `json:"schema_version"`
	Payload       json.RawMessage `json:"payload"`
	CommandID     string          `json:"command_id,omitempty"`
	CausationID   string          `json:"causation_id,omitempty"`
	OccurredAt    time.Time       `json:"occurred_at"`
}

func swarmDTO(s ports.SwarmRecord) SwarmDTO {
	return SwarmDTO{ID: s.ID, Goal: s.Goal, Template: s.Template, Status: string(s.Status), Version: s.Version, Policy: s.Policy,
		Inputs: s.Inputs, RootAgentID: s.RootAgentID, EventCursor: s.EventCursor, CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt}
}
