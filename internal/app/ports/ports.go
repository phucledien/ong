// Package ports declares the interfaces the application layer needs from
// infrastructure: storage, model providers, tools, artifacts, time and IDs.
// Adapters implement them; the composition root wires them.
package ports

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/phucledien/ong/internal/domain/effect"
)

// Clock returns the current time. Domain code receives time from it via Env.
type Clock interface{ Now() time.Time }

// IDGenerator allocates opaque, prefixed identifiers.
type IDGenerator interface{ NewID(prefix string) string }

// ErrorClass normalizes provider and tool errors (§9.1).
type ErrorClass string

const (
	ErrRateLimited    ErrorClass = "rate_limited"
	ErrTransient      ErrorClass = "transient"
	ErrInvalidRequest ErrorClass = "invalid_request"
	ErrCancelled      ErrorClass = "cancelled"
	ErrUnknownOutcome ErrorClass = "unknown_outcome"
)

// ProviderError is a classified model or tool failure.
type ProviderError struct {
	Class ErrorClass
	Err   error
}

func (e *ProviderError) Error() string { return string(e.Class) + ": " + e.Err.Error() }
func (e *ProviderError) Unwrap() error { return e.Err }

// ClassOf returns the class of err, or ErrUnknownOutcome when unclassified:
// an unexplained failure is never assumed to mean "did not happen".
func ClassOf(err error) ErrorClass {
	var pe *ProviderError
	if errors.As(err, &pe) {
		return pe.Class
	}
	return ErrUnknownOutcome
}

// ContextItem is one prior turn handed to the model, in commit order.
type ContextItem struct {
	Kind        string          `json:"kind"` // "model_output" or "tool_result"
	EffectID    string          `json:"effect_id"`
	Content     json.RawMessage `json:"content"`
	ArtifactIDs []string        `json:"artifact_ids,omitempty"`
}

// ModelRequest is a bounded, provider-neutral model call.
type ModelRequest struct {
	OperationID string
	// Attempt is the persisted attempt number (1-based). It changes on retry;
	// OperationID does not.
	Attempt         int
	Model           string
	Fixture         string
	Turn            int
	Goal            string
	Context         []ContextItem
	MaxOutputTokens int
}

// Usage is the token usage a provider reports.
type Usage struct {
	InputTokens  int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`
}

// ModelResponse is a normalized provider response. Output must be a
// structured agent.ModelAction document.
type ModelResponse struct {
	Output            json.RawMessage
	FinishReason      string
	ProviderRequestID string
	Usage             Usage
}

// ModelProvider generates one structured response. It is called outside any
// database transaction.
type ModelProvider interface {
	ID() string
	Generate(ctx context.Context, req ModelRequest) (ModelResponse, error)
}

// ToolDefinition describes a registered tool (§9.2).
type ToolDefinition struct {
	Name                 string
	Version              string
	InputSchema          json.RawMessage
	RequiredCapabilities []string
	SideEffectClass      effect.SafetyClass
	RequiresApproval     bool
	Timeout              time.Duration
}

// ToolRequest is one tool call. Grants are checked by the runtime, never
// supplied by the model.
type ToolRequest struct {
	SwarmID     string
	AgentID     string
	OperationID string
	Arguments   json.RawMessage
}

// ProducedArtifact is a blob a tool published to the artifact store.
type ProducedArtifact struct {
	Blob
	MediaType string
}

// ToolResult is a successful tool execution.
type ToolResult struct {
	Output    json.RawMessage
	Artifacts []ProducedArtifact
}

// Tool executes one registered tool.
type Tool interface {
	Definition() ToolDefinition
	Execute(ctx context.Context, req ToolRequest) (ToolResult, error)
}

// ToolRegistry is the explicit, deny-by-default tool catalog.
type ToolRegistry interface {
	Lookup(name string) (Tool, bool)
	SafetyClasses() map[string]effect.SafetyClass
}

// Blob identifies immutable content in the artifact store.
type Blob struct {
	SHA256     string
	Size       int64
	StorageKey string
}

// ArtifactStore stores immutable content by hash. Put publishes the blob
// durably before returning, so a database reference never points at a
// missing file.
type ArtifactStore interface {
	Put(ctx context.Context, src io.Reader, maxBytes int64) (Blob, error)
	Open(ctx context.Context, storageKey string) (io.ReadCloser, error)
}
