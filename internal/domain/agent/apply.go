package agent

import "fmt"

// Apply folds one accepted event into the projection. It is deterministic,
// performs no I/O and returns a new State without mutating its input.
func Apply(s State, e Event) (State, error) {
	if e.Seq != s.Version+1 {
		return s, fmt.Errorf("%w: event seq %d after version %d", ErrSequence, e.Seq, s.Version)
	}
	if e.Payload == nil || e.Payload.EventType() != e.Type {
		return s, fmt.Errorf("%w: event %s has payload %T", ErrValidation, e.Type, e.Payload)
	}
	if err := e.Payload.validate(); err != nil {
		return s, err
	}
	if !s.Exists() {
		if e.Type != EventCreated || e.AgentID == "" {
			return s, fmt.Errorf("%w: first event must be %s with an agent id", ErrSequence, EventCreated)
		}
	} else if e.AgentID != s.ID {
		return s, fmt.Errorf("%w: event for %s applied to %s", ErrSequence, e.AgentID, s.ID)
	}
	n := s.clone()
	move := func(to Status) error {
		if !CanTransition(n.Status, to) {
			return fmt.Errorf("%w: %s -> %s on %s", ErrInvalidTransition, n.Status, to, e.Type)
		}
		n.Status = to
		if to != StatusRunning {
			n.ActivationWorkItem, n.ActivationFence = "", 0
		}
		return nil
	}
	expectWait := func(kind WaitKind, effectID string) error {
		if n.Waiting == nil || n.Waiting.Kind != kind || n.Waiting.EffectID != effectID {
			return fmt.Errorf("%w: %s for %s", ErrReceiptMismatch, e.Type, effectID)
		}
		return nil
	}
	var err error
	switch p := e.Payload.(type) {
	case Created:
		if s.Exists() {
			return s, fmt.Errorf("%w: agent already created", ErrInvalidTransition)
		}
		n = State{
			ID: e.AgentID, SwarmID: p.SwarmID, ParentID: p.ParentID, Role: p.Role, Goal: p.Goal,
			Model: p.Model, Grants: p.Grants, Limits: p.Limits, Status: StatusCreated, CreatedAt: e.OccurredAt,
		}
		n = n.clone()
	case Scheduled:
		err = move(StatusReady)
	case Activated:
		if n.Status == StatusRunning {
			// Lease takeover: the same work item, claimed again with a higher fence.
			if p.WorkItemID != n.ActivationWorkItem || p.Fence <= n.ActivationFence {
				return s, fmt.Errorf("%w: takeover by %s fence %d of %s fence %d", ErrInvalidTransition, p.WorkItemID, p.Fence, n.ActivationWorkItem, n.ActivationFence)
			}
		} else if err = move(StatusRunning); err != nil {
			break
		}
		n.Steps++
		n.ActivationWorkItem, n.ActivationFence = p.WorkItemID, p.Fence
	case ModelRequested:
		if p.Turn != n.ModelTurns+1 {
			return s, fmt.Errorf("%w: model turn %d after %d", ErrSequence, p.Turn, n.ModelTurns)
		}
		if err = move(StatusWaitingModel); err == nil {
			n.ModelTurns = p.Turn
			n.Waiting = &WaitCondition{Kind: WaitModel, EffectID: p.EffectID}
			n.Pending = nil
		}
	case ModelCompleted:
		if err = expectWait(WaitModel, p.EffectID); err == nil {
			if err = move(StatusReady); err == nil {
				n.Waiting = nil
				n.Pending = &Input{Kind: WaitModel, EffectID: p.EffectID, ReceiptID: p.ReceiptID, Outcome: p.Outcome}
				n.History = append(n.History, HistoryEntry{Kind: WaitModel, EffectID: p.EffectID, ReceiptID: p.ReceiptID})
			}
		}
	case ToolRequested:
		if err = move(StatusWaitingTool); err == nil {
			n.ToolCalls++
			n.Waiting = &WaitCondition{Kind: WaitTool, EffectID: p.EffectID}
			n.Pending = nil
		}
	case ToolCompleted:
		if err = expectWait(WaitTool, p.EffectID); err == nil {
			if err = move(StatusReady); err == nil {
				n.Waiting = nil
				n.Pending = &Input{Kind: WaitTool, EffectID: p.EffectID, ReceiptID: p.ReceiptID, Outcome: p.Outcome}
				n.History = append(n.History, HistoryEntry{Kind: WaitTool, EffectID: p.EffectID, ReceiptID: p.ReceiptID})
				n.Artifacts = append(n.Artifacts, p.ArtifactIDs...)
			}
		}
	case ToolOutcomeUnknown:
		if err = expectWait(WaitTool, p.EffectID); err == nil {
			if err = move(StatusPaused); err == nil {
				n.Waiting = nil
				n.Pending = nil
				n.UnresolvedEffect = strp(p.EffectID)
				n.FailureCode = strp("unknown_effect_outcome")
				n.FailureMessage = strp("tool effect " + p.EffectID + " has an unknown outcome and needs reconciliation")
			}
		}
	case Completed:
		if err = move(StatusCompleted); err == nil {
			n.ResultRef = strp(p.ResultRef)
			n.ResultSummary = strp(p.Summary)
			n.Pending = nil
		}
	case Failed:
		if err = move(StatusFailed); err == nil {
			n.FailureCode = strp(p.Code)
			n.FailureMessage = strp(p.Message)
			n.Pending = nil
			n.Waiting = nil
		}
	case Cancelled:
		if err = move(StatusCancelled); err == nil {
			n.Waiting, n.Pending, n.UnresolvedEffect = nil, nil, nil
			n.FailureCode = strp("cancelled")
			n.FailureMessage = strp(p.Reason)
		}
	case Resumed:
		if n.UnresolvedEffect == nil || *n.UnresolvedEffect != p.EffectID {
			return s, fmt.Errorf("%w: resume for %s", ErrReceiptMismatch, p.EffectID)
		}
		if err = move(StatusReady); err == nil {
			n.UnresolvedEffect, n.FailureCode, n.FailureMessage = nil, nil, nil
			n.Pending = &Input{Kind: WaitTool, EffectID: p.EffectID, ReceiptID: p.ReceiptID, Outcome: p.Outcome}
			n.History = append(n.History, HistoryEntry{Kind: WaitTool, EffectID: p.EffectID, ReceiptID: p.ReceiptID})
		}
	default:
		return s, fmt.Errorf("%w: no reducer for %T", ErrUnsupportedSchema, p)
	}
	if err != nil {
		return s, err
	}
	n.Version = e.Seq
	n.UpdatedAt = e.OccurredAt
	return n, checkInvariants(n)
}

// Evolve folds events in order.
func Evolve(s State, events []Event) (State, error) {
	for _, e := range events {
		var err error
		if s, err = Apply(s, e); err != nil {
			return s, err
		}
	}
	return s, nil
}

// Replay rebuilds a projection from an agent's full ordered journal.
func Replay(events []Event) (State, error) { return Evolve(State{}, events) }

// checkInvariants enforces the §5.3 state invariants after every event.
func checkInvariants(s State) error {
	bad := func(msg string) error { return fmt.Errorf("%w: invariant: %s", ErrInvalidTransition, msg) }
	switch {
	case s.Status == StatusCompleted && (s.ResultRef == nil || *s.ResultRef == ""):
		return bad("completed without result reference")
	case s.Status.Terminal() && s.Waiting != nil:
		return bad("terminal agent with a wait condition")
	case s.Status == StatusWaitingModel && (s.Waiting == nil || s.Waiting.Kind != WaitModel):
		return bad("waiting_model without a model effect")
	case s.Status == StatusWaitingTool && (s.Waiting == nil || s.Waiting.Kind != WaitTool):
		return bad("waiting_tool without a tool effect")
	case !s.Status.Waiting() && s.Waiting != nil:
		return bad("wait condition outside a waiting state")
	case (s.Status == StatusRunning) != (s.ActivationWorkItem != ""):
		return bad("activation lease recorded outside running")
	case s.UnresolvedEffect != nil && s.Status != StatusPaused:
		return bad("unresolved effect outside paused")
	}
	return nil
}
