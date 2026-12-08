// Package effect defines durable effect intents, their dispatch statuses and
// receipt outcomes. It performs no I/O.
package effect

import "encoding/json"

// Kind is the type of nondeterministic work an effect performs.
type Kind string

const (
	KindModel Kind = "model.invoke"
	KindTool  Kind = "tool.invoke"
)

// Valid reports whether k is a known kind.
func (k Kind) Valid() bool { return k == KindModel || k == KindTool }

// SafetyClass decides what may happen after an uncertain dispatch (§7.3).
type SafetyClass string

const (
	SafetyReadOnly           SafetyClass = "read_only"
	SafetyIdempotentWrite    SafetyClass = "idempotent_write"
	SafetyQueryableWrite     SafetyClass = "queryable_write"
	SafetyNonIdempotentWrite SafetyClass = "non_idempotent_write"
	SafetyModel              SafetyClass = "model"
)

// Valid reports whether c is a known safety class.
func (c SafetyClass) Valid() bool {
	switch c {
	case SafetyReadOnly, SafetyIdempotentWrite, SafetyQueryableWrite, SafetyNonIdempotentWrite, SafetyModel:
		return true
	}
	return false
}

// Status is the lifecycle of one logical effect.
type Status string

const (
	StatusPending                 Status = "pending"
	StatusDispatchStarted         Status = "dispatch_started"
	StatusSucceeded               Status = "succeeded"
	StatusDefinitelyFailed        Status = "definitely_failed"
	StatusUnknown                 Status = "unknown"
	StatusCancelledBeforeDispatch Status = "cancelled_before_dispatch"
)

// Terminal reports whether s is final. Unknown is not final: it awaits
// reconciliation.
func (s Status) Terminal() bool {
	return s == StatusSucceeded || s == StatusDefinitelyFailed || s == StatusCancelledBeforeDispatch
}

var statusTransitions = map[Status][]Status{
	StatusPending: {StatusDispatchStarted, StatusCancelledBeforeDispatch},
	// dispatch_started -> pending: a retry was scheduled after an attempt that
	// definitely did not execute, or that may be safely repeated.
	StatusDispatchStarted: {StatusSucceeded, StatusDefinitelyFailed, StatusUnknown, StatusPending},
	StatusUnknown:         {StatusSucceeded, StatusDefinitelyFailed},
}

// CanTransition reports whether an effect may move from -> to.
func CanTransition(from, to Status) bool {
	for _, s := range statusTransitions[from] {
		if s == to {
			return true
		}
	}
	return false
}

// Outcome is what a receipt records about one dispatch attempt.
type Outcome string

const (
	OutcomeSucceeded        Outcome = "succeeded"
	OutcomeDefinitelyFailed Outcome = "definitely_failed"
	OutcomeUnknown          Outcome = "unknown"
)

// Valid reports whether o is a known outcome.
func (o Outcome) Valid() bool {
	return o == OutcomeSucceeded || o == OutcomeDefinitelyFailed || o == OutcomeUnknown
}

// Status maps an outcome to the effect status it produces.
func (o Outcome) Status() Status { return Status(o) }

// Intent is the durable promise to perform an effect. OperationID is stable
// across attempts and is used as the provider idempotency key when supported.
type Intent struct {
	ID          string          `json:"id"`
	OperationID string          `json:"operation_id"`
	SwarmID     string          `json:"swarm_id"`
	AgentID     string          `json:"agent_id"`
	Kind        Kind            `json:"kind"`
	SafetyClass SafetyClass     `json:"safety_class"`
	Request     json.RawMessage `json:"request"`
}

// ModelRequest is the persisted request of a model.invoke effect. Context is
// assembled from the agent's history at dispatch, not stored here.
type ModelRequest struct {
	Turn int `json:"turn"`
}

// ToolRequest is the persisted request of a tool.invoke effect.
type ToolRequest struct {
	Tool      string          `json:"tool"`
	Arguments json.RawMessage `json:"arguments"`
}

// RetryAfterUncertainDispatch reports whether an effect whose previous
// attempt may have executed can be invoked again with the same operation ID
// (§7.3). Reads, idempotent writes and model calls may be repeated (model
// calls may be billed twice). Writes that are queryable or non-idempotent
// are never repeated blindly: there is no reconciler yet, so queryable
// writes take the conservative path too (ADR 0006).
func RetryAfterUncertainDispatch(c SafetyClass) bool {
	switch c {
	case SafetyReadOnly, SafetyIdempotentWrite, SafetyModel:
		return true
	}
	return false
}
