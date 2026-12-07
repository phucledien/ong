package agent

import (
	"time"

	"github.com/phucledien/ong/internal/domain/effect"
	"github.com/phucledien/ong/internal/domain/policy"
)

// ID identifies an agent. IDs are opaque strings supplied by the caller.
type ID string

// ModelPolicy selects the model an agent uses.
type ModelPolicy struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	// Fixture names the deterministic script when Provider is "scripted".
	Fixture string `json:"fixture,omitempty"`
}

// Limits bounds one agent's work.
type Limits struct {
	MaxSteps int `json:"max_steps"`
}

// WaitKind says what a waiting agent waits for.
type WaitKind string

const (
	WaitModel WaitKind = "model"
	WaitTool  WaitKind = "tool"
)

// WaitCondition points at the durable thing an agent waits for.
type WaitCondition struct {
	Kind     WaitKind `json:"kind"`
	EffectID string   `json:"effect_id"`
}

// Input is a committed receipt the agent has not consumed yet.
type Input struct {
	Kind      WaitKind       `json:"kind"`
	EffectID  string         `json:"effect_id"`
	ReceiptID string         `json:"receipt_id"`
	Outcome   effect.Outcome `json:"outcome"`
}

// HistoryEntry records one completed effect, in order, for context assembly.
type HistoryEntry struct {
	Kind      WaitKind `json:"kind"`
	EffectID  string   `json:"effect_id"`
	ReceiptID string   `json:"receipt_id"`
}

// State is the agent projection. It is rebuilt exactly by folding the agent's
// events with Apply.
type State struct {
	ID       ID            `json:"id"`
	SwarmID  string        `json:"swarm_id"`
	ParentID *ID           `json:"parent_id,omitempty"`
	Role     string        `json:"role"`
	Goal     string        `json:"goal"`
	Model    ModelPolicy   `json:"model"`
	Grants   policy.Grants `json:"grants"`
	Limits   Limits        `json:"limits"`
	Status   Status        `json:"status"`
	// Version is the sequence number of the last applied event. It doubles as
	// the optimistic-concurrency version of the aggregate.
	Version    int64          `json:"version"`
	Steps      int            `json:"steps"`
	ModelTurns int            `json:"model_turns"`
	ToolCalls  int            `json:"tool_calls"`
	Waiting    *WaitCondition `json:"waiting,omitempty"`
	Pending    *Input         `json:"pending,omitempty"`
	// ActivationWorkItem and ActivationFence identify the lease that owns the
	// current activation. They are set only while the agent is running.
	ActivationWorkItem string `json:"activation_work_item,omitempty"`
	ActivationFence    int64  `json:"activation_fence,omitempty"`
	// UnresolvedEffect is the effect whose unknown outcome paused the agent.
	UnresolvedEffect *string        `json:"unresolved_effect,omitempty"`
	History          []HistoryEntry `json:"history,omitempty"`
	Artifacts        []string       `json:"artifacts,omitempty"`
	ResultRef        *string        `json:"result_ref,omitempty"`
	ResultSummary    *string        `json:"result_summary,omitempty"`
	FailureCode      *string        `json:"failure_code,omitempty"`
	FailureMessage   *string        `json:"failure_message,omitempty"`
	CreatedAt        time.Time      `json:"created_at"`
	UpdatedAt        time.Time      `json:"updated_at"`
}

// Exists reports whether the state has been created.
func (s State) Exists() bool { return s.ID != "" }

// clone deep-copies the slices and pointers so Apply never mutates its input.
func (s State) clone() State {
	c := s
	if s.ParentID != nil {
		p := *s.ParentID
		c.ParentID = &p
	}
	c.Grants = append(policy.Grants(nil), s.Grants...)
	if s.Waiting != nil {
		w := *s.Waiting
		c.Waiting = &w
	}
	if s.Pending != nil {
		p := *s.Pending
		c.Pending = &p
	}
	c.History = append([]HistoryEntry(nil), s.History...)
	c.Artifacts = append([]string(nil), s.Artifacts...)
	c.UnresolvedEffect = cloneStr(s.UnresolvedEffect)
	c.ResultRef = cloneStr(s.ResultRef)
	c.ResultSummary = cloneStr(s.ResultSummary)
	c.FailureCode = cloneStr(s.FailureCode)
	c.FailureMessage = cloneStr(s.FailureMessage)
	return c
}

func cloneStr(p *string) *string {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func strp(s string) *string { return &s }

// hasArtifact reports whether id was produced by one of this agent's tools.
func (s State) hasArtifact(id string) bool {
	for _, a := range s.Artifacts {
		if a == id {
			return true
		}
	}
	return false
}
