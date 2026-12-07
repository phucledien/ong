package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"time"

	"github.com/phucledien/ong/internal/domain/effect"
	"github.com/phucledien/ong/internal/domain/policy"
)

// EventType names an accepted transition. Names are dot-separated past tense.
type EventType string

const (
	EventCreated            EventType = "agent.created"
	EventScheduled          EventType = "agent.scheduled"
	EventActivated          EventType = "agent.activated"
	EventModelRequested     EventType = "model.requested"
	EventModelCompleted     EventType = "model.completed"
	EventToolRequested      EventType = "tool.requested"
	EventToolCompleted      EventType = "tool.completed"
	EventToolOutcomeUnknown EventType = "tool.outcome_unknown"
	EventCompleted          EventType = "agent.completed"
	EventFailed             EventType = "agent.failed"
	EventCancelled          EventType = "agent.cancelled"
	EventResumed            EventType = "agent.resumed"
)

// SchemaVersion is the payload schema version written by this code.
const SchemaVersion = 1

// Event is an immutable record of an accepted agent transition.
type Event struct {
	ID            string
	AgentID       ID
	Seq           int64
	Type          EventType
	SchemaVersion int
	CommandID     string
	CausationID   string
	OccurredAt    time.Time
	Payload       Payload
}

// Payload is the typed body of an event.
type Payload interface {
	EventType() EventType
	validate() error
}

// Created starts an agent.
type Created struct {
	SwarmID  string        `json:"swarm_id"`
	ParentID *ID           `json:"parent_id,omitempty"`
	Role     string        `json:"role"`
	Goal     string        `json:"goal"`
	Model    ModelPolicy   `json:"model"`
	Grants   policy.Grants `json:"grants"`
	Limits   Limits        `json:"limits"`
}

// Scheduled marks a created agent ready for its first activation.
type Scheduled struct{}

// Activated records that a worker claimed an activation under a lease.
type Activated struct {
	WorkItemID string `json:"work_item_id"`
	Fence      int64  `json:"fence"`
}

// ModelRequested commits a model effect intent.
type ModelRequested struct {
	EffectID    string `json:"effect_id"`
	OperationID string `json:"operation_id"`
	Turn        int    `json:"turn"`
}

// ModelCompleted records a committed model receipt and wakes the agent.
type ModelCompleted struct {
	EffectID  string         `json:"effect_id"`
	ReceiptID string         `json:"receipt_id"`
	Outcome   effect.Outcome `json:"outcome"`
}

// ToolRequested commits a tool effect intent.
type ToolRequested struct {
	EffectID    string `json:"effect_id"`
	OperationID string `json:"operation_id"`
	Tool        string `json:"tool"`
}

// ToolCompleted records a committed tool receipt with a known outcome.
type ToolCompleted struct {
	EffectID    string         `json:"effect_id"`
	ReceiptID   string         `json:"receipt_id"`
	Outcome     effect.Outcome `json:"outcome"`
	ArtifactIDs []string       `json:"artifact_ids,omitempty"`
}

// ToolOutcomeUnknown records a tool receipt whose outcome is unknown. The
// agent pauses until the effect is reconciled.
type ToolOutcomeUnknown struct {
	EffectID  string `json:"effect_id"`
	ReceiptID string `json:"receipt_id"`
}

// Completed records an accepted final result.
type Completed struct {
	ResultRef string `json:"result_ref"`
	Summary   string `json:"summary"`
}

// Cancelled records a cancellation. Effects already dispatched may still
// complete; their receipts are recorded but do not wake the agent.
type Cancelled struct {
	Reason string `json:"reason"`
}

// Resumed records an explicit resume of a paused agent after an operator
// reconciled the unknown effect that paused it.
type Resumed struct {
	EffectID  string         `json:"effect_id"`
	ReceiptID string         `json:"receipt_id"`
	Outcome   effect.Outcome `json:"outcome"`
}

// Failed records a terminal failure with a stable error code.
type Failed struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (Created) EventType() EventType            { return EventCreated }
func (Scheduled) EventType() EventType          { return EventScheduled }
func (Activated) EventType() EventType          { return EventActivated }
func (ModelRequested) EventType() EventType     { return EventModelRequested }
func (ModelCompleted) EventType() EventType     { return EventModelCompleted }
func (ToolRequested) EventType() EventType      { return EventToolRequested }
func (ToolCompleted) EventType() EventType      { return EventToolCompleted }
func (ToolOutcomeUnknown) EventType() EventType { return EventToolOutcomeUnknown }
func (Completed) EventType() EventType          { return EventCompleted }
func (Failed) EventType() EventType             { return EventFailed }
func (Cancelled) EventType() EventType          { return EventCancelled }
func (Resumed) EventType() EventType            { return EventResumed }

func required(fields ...string) error {
	for i := 0; i+1 < len(fields); i += 2 {
		if fields[i+1] == "" {
			return fmt.Errorf("%w: %s is required", ErrValidation, fields[i])
		}
	}
	return nil
}

func (p Created) validate() error {
	if err := required("swarm_id", p.SwarmID, "role", p.Role, "goal", p.Goal, "model.provider", p.Model.Provider); err != nil {
		return err
	}
	if p.Limits.MaxSteps < 1 {
		return fmt.Errorf("%w: limits.max_steps must be positive", ErrValidation)
	}
	return nil
}
func (Scheduled) validate() error { return nil }
func (p Activated) validate() error {
	if err := required("work_item_id", p.WorkItemID); err != nil {
		return err
	}
	if p.Fence < 1 {
		return fmt.Errorf("%w: fence must be positive", ErrValidation)
	}
	return nil
}
func (p ModelRequested) validate() error {
	if err := required("effect_id", p.EffectID, "operation_id", p.OperationID); err != nil {
		return err
	}
	if p.Turn < 1 {
		return fmt.Errorf("%w: turn must be positive", ErrValidation)
	}
	return nil
}
func (p ModelCompleted) validate() error {
	if err := required("effect_id", p.EffectID, "receipt_id", p.ReceiptID); err != nil {
		return err
	}
	if p.Outcome != effect.OutcomeSucceeded && p.Outcome != effect.OutcomeDefinitelyFailed && p.Outcome != effect.OutcomeUnknown {
		return fmt.Errorf("%w: bad outcome %q", ErrValidation, p.Outcome)
	}
	return nil
}
func (p ToolRequested) validate() error {
	return required("effect_id", p.EffectID, "operation_id", p.OperationID, "tool", p.Tool)
}
func (p ToolCompleted) validate() error {
	if err := required("effect_id", p.EffectID, "receipt_id", p.ReceiptID); err != nil {
		return err
	}
	if p.Outcome != effect.OutcomeSucceeded && p.Outcome != effect.OutcomeDefinitelyFailed {
		return fmt.Errorf("%w: tool.completed needs a known outcome, got %q", ErrValidation, p.Outcome)
	}
	return nil
}
func (p ToolOutcomeUnknown) validate() error {
	return required("effect_id", p.EffectID, "receipt_id", p.ReceiptID)
}
func (p Completed) validate() error {
	return required("result_ref", p.ResultRef, "summary", p.Summary)
}
func (p Failed) validate() error    { return required("code", p.Code) }
func (p Cancelled) validate() error { return required("reason", p.Reason) }
func (p Resumed) validate() error {
	if err := required("effect_id", p.EffectID, "receipt_id", p.ReceiptID); err != nil {
		return err
	}
	if p.Outcome != effect.OutcomeSucceeded && p.Outcome != effect.OutcomeDefinitelyFailed {
		return fmt.Errorf("%w: resume needs a known outcome, got %q", ErrValidation, p.Outcome)
	}
	return nil
}

// EncodePayload validates and serializes a payload.
func EncodePayload(p Payload) (json.RawMessage, error) {
	if err := p.validate(); err != nil {
		return nil, err
	}
	return json.Marshal(p)
}

// DecodePayload parses a stored payload strictly. Unknown event types, schema
// versions and fields are rejected rather than ignored.
func DecodePayload(t EventType, schemaVersion int, raw []byte) (Payload, error) {
	if schemaVersion != SchemaVersion {
		return nil, fmt.Errorf("%w: %s version %d", ErrUnsupportedSchema, t, schemaVersion)
	}
	var p Payload
	switch t {
	case EventCreated:
		p = &Created{}
	case EventScheduled:
		p = &Scheduled{}
	case EventActivated:
		p = &Activated{}
	case EventModelRequested:
		p = &ModelRequested{}
	case EventModelCompleted:
		p = &ModelCompleted{}
	case EventToolRequested:
		p = &ToolRequested{}
	case EventToolCompleted:
		p = &ToolCompleted{}
	case EventToolOutcomeUnknown:
		p = &ToolOutcomeUnknown{}
	case EventCompleted:
		p = &Completed{}
	case EventFailed:
		p = &Failed{}
	case EventCancelled:
		p = &Cancelled{}
	case EventResumed:
		p = &Resumed{}
	default:
		return nil, fmt.Errorf("%w: unknown event type %q", ErrUnsupportedSchema, t)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(p); err != nil {
		return nil, fmt.Errorf("%w: decode %s: %v", ErrValidation, t, err)
	}
	// Dereference so callers always see value types.
	var v Payload
	switch x := p.(type) {
	case *Created:
		v = *x
	case *Scheduled:
		v = *x
	case *Activated:
		v = *x
	case *ModelRequested:
		v = *x
	case *ModelCompleted:
		v = *x
	case *ToolRequested:
		v = *x
	case *ToolCompleted:
		v = *x
	case *ToolOutcomeUnknown:
		v = *x
	case *Completed:
		v = *x
	case *Failed:
		v = *x
	case *Cancelled:
		v = *x
	case *Resumed:
		v = *x
	}
	if err := v.validate(); err != nil {
		return nil, err
	}
	return v, nil
}
