package agent

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/phucledien/ong/internal/domain/effect"
	"github.com/phucledien/ong/internal/domain/policy"
)

// Failure codes recorded on agent.failed. Stable lower snake_case.
const (
	FailStepLimitExceeded      = "step_limit_exceeded"
	FailModelFailed            = "model_failed"
	FailToolFailed             = "tool_failed"
	FailInvalidModelOutput     = "invalid_model_output"
	FailPolicyDenied           = "policy_denied"
	FailUnknownTool            = "unknown_tool"
	FailOutputContractViolated = "output_contract_violation"
	FailModelReported          = "model_reported_failure"
)

// IDSource allocates opaque identifiers. Decide receives it explicitly.
type IDSource interface {
	NewID(prefix string) string
}

// Env carries the nondeterministic inputs of one decision.
type Env struct {
	Now       time.Time
	IDs       IDSource
	CommandID string
}

// Decision is what Decide proposes: events to append and effects to enqueue.
// Nothing happens until the caller commits it atomically.
type Decision struct {
	Events  []Event
	Effects []effect.Intent
}

// Command is an instruction to the agent aggregate.
type Command interface{ isCommand() }

// Create creates a new agent and schedules its first activation.
type Create struct {
	AgentID  ID
	SwarmID  string
	ParentID *ID
	Role     string
	Goal     string
	Model    ModelPolicy
	Grants   policy.Grants
	Limits   Limits
}

// Activate starts a bounded activation under a work-item lease.
type Activate struct {
	WorkItemID string
	Fence      int64
}

// Step runs one bounded decision on the pending input.
type Step struct {
	// InputReceiptID must equal the pending input's receipt, if any.
	InputReceiptID string
	// ModelOutput is the raw output of the pending model receipt.
	ModelOutput []byte
	// Tools maps each registered tool to its side-effect class. A tool
	// missing here is denied.
	Tools map[string]effect.SafetyClass
}

// Cancel cancels a non-terminal agent.
type Cancel struct {
	Reason string
}

// Resume resumes an agent paused by an unknown effect outcome, once that
// outcome has been reconciled into a receipt.
type Resume struct {
	EffectID  string
	ReceiptID string
	Outcome   effect.Outcome
}

// RecordReceipt wakes an agent with a committed effect receipt.
type RecordReceipt struct {
	Kind        WaitKind
	EffectID    string
	ReceiptID   string
	Outcome     effect.Outcome
	ArtifactIDs []string
}

func (Create) isCommand()        {}
func (Activate) isCommand()      {}
func (Step) isCommand()          {}
func (RecordReceipt) isCommand() {}
func (Cancel) isCommand()        {}
func (Resume) isCommand()        {}

// Decide validates cmd against state and returns the proposed changes. It
// performs no I/O and never mutates state.
func Decide(state State, cmd Command, env Env) (Decision, error) {
	if env.IDs == nil {
		return Decision{}, fmt.Errorf("%w: env.IDs is required", ErrValidation)
	}
	if state.Exists() && state.Status.Terminal() {
		return Decision{}, fmt.Errorf("%w: %s is %s", ErrTerminal, state.ID, state.Status)
	}
	b := builder{state: state, env: env}
	var err error
	switch c := cmd.(type) {
	case Create:
		err = b.create(c)
	case Activate:
		err = b.activate(c)
	case Step:
		err = b.step(c)
	case RecordReceipt:
		err = b.receipt(c)
	case Cancel:
		err = b.cancel(c)
	case Resume:
		err = b.resume(c)
	default:
		err = fmt.Errorf("%w: unknown command %T", ErrValidation, cmd)
	}
	if err != nil {
		return Decision{}, err
	}
	// Check the proposal folds cleanly, so a bad decision never reaches storage.
	if _, err := Evolve(state, b.d.Events); err != nil {
		return Decision{}, fmt.Errorf("decision does not apply: %w", err)
	}
	return b.d, nil
}

type builder struct {
	state State
	env   Env
	d     Decision
}

func (b *builder) emit(causation string, p Payload) {
	b.d.Events = append(b.d.Events, Event{
		ID:            b.env.IDs.NewID("ev"),
		Seq:           b.state.Version + int64(len(b.d.Events)) + 1,
		Type:          p.EventType(),
		SchemaVersion: SchemaVersion,
		CommandID:     b.env.CommandID,
		CausationID:   causation,
		OccurredAt:    b.env.Now,
		Payload:       p,
	})
}

func (b *builder) setAgentID(id ID) {
	for i := range b.d.Events {
		b.d.Events[i].AgentID = id
	}
}

func (b *builder) create(c Create) error {
	if b.state.Exists() {
		return fmt.Errorf("%w: agent %s already exists", ErrInvalidTransition, b.state.ID)
	}
	if c.AgentID == "" {
		return fmt.Errorf("%w: agent id is required", ErrValidation)
	}
	p := Created{SwarmID: c.SwarmID, ParentID: c.ParentID, Role: c.Role, Goal: c.Goal, Model: c.Model, Grants: c.Grants, Limits: c.Limits}
	if p.Grants == nil {
		p.Grants = policy.Grants{}
	}
	if err := p.validate(); err != nil {
		return err
	}
	b.emit("", p)
	b.emit("", Scheduled{})
	b.setAgentID(c.AgentID)
	return nil
}

func (b *builder) activate(c Activate) error {
	s := b.state
	takeover := s.Status == StatusRunning && c.WorkItemID == s.ActivationWorkItem && c.Fence > s.ActivationFence
	if s.Status != StatusReady && !takeover {
		return fmt.Errorf("%w: activate from %s (work item %s fence %d; running under %s fence %d)",
			ErrInvalidTransition, s.Status, c.WorkItemID, c.Fence, s.ActivationWorkItem, s.ActivationFence)
	}
	b.emit(c.WorkItemID, Activated{WorkItemID: c.WorkItemID, Fence: c.Fence})
	b.setAgentID(b.state.ID)
	return nil
}

func (b *builder) fail(code, msg string) {
	b.emit("", Failed{Code: code, Message: msg})
}

func (b *builder) step(c Step) error {
	s := b.state
	if s.Status != StatusRunning {
		return fmt.Errorf("%w: step from %s", ErrInvalidTransition, s.Status)
	}
	defer b.setAgentID(s.ID)
	in := s.Pending
	if in != nil && c.InputReceiptID != in.ReceiptID {
		return fmt.Errorf("%w: step input %q, pending %q", ErrReceiptMismatch, c.InputReceiptID, in.ReceiptID)
	}
	if s.Steps > s.Limits.MaxSteps {
		b.fail(FailStepLimitExceeded, fmt.Sprintf("used %d of %d steps", s.Steps, s.Limits.MaxSteps))
		return nil
	}
	switch {
	case in == nil:
		if s.ModelTurns != 0 {
			return fmt.Errorf("%w: running with no pending input after %d model turns", ErrInvalidTransition, s.ModelTurns)
		}
		return b.requestModel()
	case in.Kind == WaitTool:
		if in.Outcome != effect.OutcomeSucceeded {
			b.fail(FailToolFailed, fmt.Sprintf("tool effect %s: %s", in.EffectID, in.Outcome))
			return nil
		}
		return b.requestModel()
	case in.Kind == WaitModel:
		if in.Outcome != effect.OutcomeSucceeded {
			b.fail(FailModelFailed, fmt.Sprintf("model effect %s: %s", in.EffectID, in.Outcome))
			return nil
		}
		a, err := ParseModelAction(c.ModelOutput)
		if err != nil {
			b.fail(FailInvalidModelOutput, err.Error())
			return nil
		}
		switch a.Action {
		case ActionToolCall:
			if !s.Grants.Allows(a.Tool) {
				b.fail(FailPolicyDenied, fmt.Sprintf("tool %q is not granted", a.Tool))
				return nil
			}
			class, ok := c.Tools[a.Tool]
			if !ok {
				b.fail(FailUnknownTool, fmt.Sprintf("tool %q is not registered", a.Tool))
				return nil
			}
			return b.requestTool(a, class)
		case ActionFinal:
			o := a.Output
			switch {
			case o.Summary == "" || len(o.Summary) > MaxSummaryBytes:
				b.fail(FailOutputContractViolated, "summary must be 1 to 4096 bytes")
			case !s.hasArtifact(o.ArtifactID):
				b.fail(FailOutputContractViolated, fmt.Sprintf("artifact %q was not produced by this agent", o.ArtifactID))
			default:
				b.emit(in.ReceiptID, Completed{ResultRef: o.ArtifactID, Summary: o.Summary})
			}
			return nil
		default: // ActionFail
			b.fail(FailModelReported, a.Reason)
			return nil
		}
	}
	return fmt.Errorf("%w: unknown pending input kind %q", ErrInvalidTransition, in.Kind)
}

func (b *builder) requestModel() error {
	s := b.state
	turn := s.ModelTurns + 1
	effID := b.env.IDs.NewID("ef")
	op := fmt.Sprintf("%s:model:%d", s.ID, turn)
	req, err := json.Marshal(effect.ModelRequest{Turn: turn})
	if err != nil {
		return err
	}
	b.emit(causationOf(s), ModelRequested{EffectID: effID, OperationID: op, Turn: turn})
	b.d.Effects = append(b.d.Effects, effect.Intent{
		ID: effID, OperationID: op, SwarmID: s.SwarmID, AgentID: string(s.ID),
		Kind: effect.KindModel, SafetyClass: effect.SafetyModel, Request: req,
	})
	return nil
}

func (b *builder) requestTool(a ModelAction, class effect.SafetyClass) error {
	s := b.state
	effID := b.env.IDs.NewID("ef")
	op := fmt.Sprintf("%s:tool:%d", s.ID, s.ToolCalls+1)
	req, err := json.Marshal(effect.ToolRequest{Tool: a.Tool, Arguments: a.Arguments})
	if err != nil {
		return err
	}
	b.emit(causationOf(s), ToolRequested{EffectID: effID, OperationID: op, Tool: a.Tool})
	b.d.Effects = append(b.d.Effects, effect.Intent{
		ID: effID, OperationID: op, SwarmID: s.SwarmID, AgentID: string(s.ID),
		Kind: effect.KindTool, SafetyClass: class, Request: req,
	})
	return nil
}

func causationOf(s State) string {
	if s.Pending != nil {
		return s.Pending.ReceiptID
	}
	return ""
}

func (b *builder) receipt(c RecordReceipt) error {
	s := b.state
	if !c.Outcome.Valid() {
		return fmt.Errorf("%w: outcome %q", ErrValidation, c.Outcome)
	}
	if s.Waiting == nil || s.Waiting.EffectID != c.EffectID || s.Waiting.Kind != c.Kind {
		return fmt.Errorf("%w: got %s %s, agent %s waits for %+v", ErrReceiptMismatch, c.Kind, c.EffectID, s.Status, s.Waiting)
	}
	defer b.setAgentID(s.ID)
	switch c.Kind {
	case WaitModel:
		b.emit(c.ReceiptID, ModelCompleted{EffectID: c.EffectID, ReceiptID: c.ReceiptID, Outcome: c.Outcome})
	case WaitTool:
		if c.Outcome == effect.OutcomeUnknown {
			b.emit(c.ReceiptID, ToolOutcomeUnknown{EffectID: c.EffectID, ReceiptID: c.ReceiptID})
			return nil
		}
		if c.Outcome != effect.OutcomeSucceeded && len(c.ArtifactIDs) > 0 {
			return fmt.Errorf("%w: failed tool receipt cannot carry artifacts", ErrValidation)
		}
		b.emit(c.ReceiptID, ToolCompleted{EffectID: c.EffectID, ReceiptID: c.ReceiptID, Outcome: c.Outcome, ArtifactIDs: c.ArtifactIDs})
	default:
		return fmt.Errorf("%w: receipt kind %q", ErrValidation, c.Kind)
	}
	return nil
}

func (b *builder) cancel(c Cancel) error {
	if c.Reason == "" {
		return fmt.Errorf("%w: cancel reason is required", ErrValidation)
	}
	b.emit("", Cancelled{Reason: c.Reason})
	b.setAgentID(b.state.ID)
	return nil
}

func (b *builder) resume(c Resume) error {
	s := b.state
	if s.Status != StatusPaused || s.UnresolvedEffect == nil {
		return fmt.Errorf("%w: resume from %s", ErrInvalidTransition, s.Status)
	}
	if *s.UnresolvedEffect != c.EffectID {
		return fmt.Errorf("%w: agent is paused on %s, not %s", ErrReceiptMismatch, *s.UnresolvedEffect, c.EffectID)
	}
	p := Resumed{EffectID: c.EffectID, ReceiptID: c.ReceiptID, Outcome: c.Outcome}
	if err := p.validate(); err != nil {
		return err
	}
	b.emit(c.ReceiptID, p)
	b.setAgentID(s.ID)
	return nil
}
