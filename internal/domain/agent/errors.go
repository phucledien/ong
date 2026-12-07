package agent

import "errors"

// Sentinel error kinds. Wrap them with context; match with errors.Is.
var (
	// ErrValidation: a command or event payload is malformed.
	ErrValidation = errors.New("validation failed")
	// ErrInvalidTransition: the command is not allowed in the current state.
	ErrInvalidTransition = errors.New("invalid state transition")
	// ErrTerminal: the agent is terminal and must not change.
	ErrTerminal = errors.New("agent is terminal")
	// ErrReceiptMismatch: a receipt does not match the effect the agent waits for.
	ErrReceiptMismatch = errors.New("receipt does not match the awaited effect")
	// ErrSequence: an event is out of order for this agent.
	ErrSequence = errors.New("event out of sequence")
	// ErrUnsupportedSchema: an event uses an unknown type or schema version.
	ErrUnsupportedSchema = errors.New("unsupported event schema")
)
