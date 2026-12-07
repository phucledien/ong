package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// MaxModelOutputBytes bounds a structured model response.
const MaxModelOutputBytes = 64 << 10

// MaxSummaryBytes bounds the summary of a final output.
const MaxSummaryBytes = 4096

// Action types a model may propose. The runtime decides whether to accept.
const (
	ActionToolCall = "tool_call"
	ActionFinal    = "final"
	ActionFail     = "fail"
)

// ModelAction is the structured response contract every provider must
// produce. One tool call per decision in the MVP.
type ModelAction struct {
	Action    string          `json:"action"`
	Tool      string          `json:"tool,omitempty"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
	Output    *FinalOutput    `json:"output,omitempty"`
	Reason    string          `json:"reason,omitempty"`
}

// FinalOutput is the output contract of a native agent: a short summary plus
// a reference to an artifact the agent's own tools produced.
type FinalOutput struct {
	Summary    string `json:"summary"`
	ArtifactID string `json:"artifact_id"`
}

// ParseModelAction validates raw model output strictly.
func ParseModelAction(raw []byte) (ModelAction, error) {
	var a ModelAction
	if len(raw) > MaxModelOutputBytes {
		return a, fmt.Errorf("%w: model output is %d bytes, limit %d", ErrValidation, len(raw), MaxModelOutputBytes)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&a); err != nil {
		return a, fmt.Errorf("%w: model output: %v", ErrValidation, err)
	}
	if dec.More() {
		return a, fmt.Errorf("%w: model output has trailing data", ErrValidation)
	}
	switch a.Action {
	case ActionToolCall:
		if a.Tool == "" {
			return a, fmt.Errorf("%w: tool_call needs tool", ErrValidation)
		}
		if t := bytes.TrimSpace(a.Arguments); len(t) == 0 || t[0] != '{' {
			return a, fmt.Errorf("%w: tool_call arguments must be a JSON object", ErrValidation)
		}
		if a.Output != nil || a.Reason != "" {
			return a, fmt.Errorf("%w: tool_call must not carry output or reason", ErrValidation)
		}
	case ActionFinal:
		if a.Output == nil {
			return a, fmt.Errorf("%w: final needs output", ErrValidation)
		}
		if a.Tool != "" || len(a.Arguments) > 0 || a.Reason != "" {
			return a, fmt.Errorf("%w: final must carry only output", ErrValidation)
		}
	case ActionFail:
		if a.Reason == "" {
			return a, fmt.Errorf("%w: fail needs reason", ErrValidation)
		}
	default:
		return a, fmt.Errorf("%w: unknown action %q", ErrValidation, a.Action)
	}
	return a, nil
}
