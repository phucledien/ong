package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/phucledien/ong/internal/app/journal"
	"github.com/phucledien/ong/internal/app/ports"
	"github.com/phucledien/ong/internal/domain/agent"
	"github.com/phucledien/ong/internal/domain/effect"
)

// ErrInvalidState: the request is well formed but the target's current state
// does not allow it (for example, resuming an agent that is not paused).
var ErrInvalidState = errors.New("invalid state for this request")

// Control cancels swarms and resumes paused agents.
type Control struct {
	Store   ports.Store
	Clock   ports.Clock
	IDs     ports.IDGenerator
	Journal *journal.Committer
}

// CancelSwarm cancels every live agent of the swarm in one transaction.
// Undispatched effects become cancelled_before_dispatch and queued work is
// closed; effects already in flight may still complete, and their receipts
// are recorded without waking the agents. Cancelling a cancelled swarm
// returns it unchanged; cancelling a completed or failed one is refused.
func (c *Control) CancelSwarm(ctx context.Context, owner, swarmID, reason string) (ports.SwarmRecord, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "cancelled by " + owner
	}
	if len(reason) > 500 {
		return ports.SwarmRecord{}, fmt.Errorf("%w: reason longer than 500 bytes", ErrInvalidInput)
	}
	var out ports.SwarmRecord
	err := c.Store.WithTx(ctx, func(ctx context.Context, tx ports.Tx) error {
		sw, err := tx.LockSwarm(ctx, swarmID)
		if err != nil {
			return err
		}
		if sw.OwnerID != owner {
			return fmt.Errorf("swarm %s: %w", swarmID, ports.ErrNotFound)
		}
		if sw.Status.Terminal() {
			out = sw
			if sw.Status == "cancelled" {
				return nil
			}
			return fmt.Errorf("%w: swarm is already %s", ErrInvalidState, sw.Status)
		}
		agents, err := tx.SwarmAgents(ctx, swarmID)
		if err != nil {
			return err
		}
		now := c.Clock.Now()
		for _, st := range agents {
			if st.Status.Terminal() {
				continue
			}
			d, err := agent.Decide(st, agent.Cancel{Reason: reason}, agent.Env{Now: now, IDs: c.IDs, CommandID: "cancel:" + swarmID})
			if err != nil {
				return err
			}
			if _, err := c.Journal.Commit(ctx, tx, sw, st, d, now); err != nil {
				return err
			}
			if err := tx.CancelAgentWork(ctx, string(st.ID), now); err != nil {
				return err
			}
		}
		out, err = tx.LockSwarm(ctx, swarmID)
		return err
	})
	return out, err
}

// ResumeRequest reconciles the unknown effect that paused an agent.
type ResumeRequest struct {
	EffectID string          `json:"effect_id"`
	Outcome  effect.Outcome  `json:"outcome"`
	Result   json.RawMessage `json:"result,omitempty"`
	Note     string          `json:"note,omitempty"`
}

// ResumeAgent records the operator's reconciliation of an unknown effect as
// a new receipt (the unknown receipt stays) and resumes the agent, in one
// transaction. The outcome must be known: succeeded or definitely_failed.
func (c *Control) ResumeAgent(ctx context.Context, owner, agentID string, req ResumeRequest) (agent.State, error) {
	if req.Outcome != effect.OutcomeSucceeded && req.Outcome != effect.OutcomeDefinitelyFailed {
		return agent.State{}, fmt.Errorf("%w: outcome must be succeeded or definitely_failed", ErrInvalidInput)
	}
	if req.EffectID == "" {
		return agent.State{}, fmt.Errorf("%w: effect_id is required", ErrInvalidInput)
	}
	if len(req.Result) > 0 && !json.Valid(req.Result) || len(req.Result) > 1<<16 || len(req.Note) > 500 {
		return agent.State{}, fmt.Errorf("%w: result must be JSON under 64 KiB and note under 500 bytes", ErrInvalidInput)
	}
	if req.Outcome == effect.OutcomeDefinitelyFailed && len(req.Result) > 0 {
		return agent.State{}, fmt.Errorf("%w: a failed outcome takes no result", ErrInvalidInput)
	}
	peek, err := c.Store.Agent(ctx, agentID)
	if err != nil {
		return agent.State{}, err
	}
	var out agent.State
	err = c.Store.WithTx(ctx, func(ctx context.Context, tx ports.Tx) error {
		sw, err := tx.LockSwarm(ctx, peek.SwarmID)
		if err != nil {
			return err
		}
		if sw.OwnerID != owner {
			return fmt.Errorf("agent %s: %w", agentID, ports.ErrNotFound)
		}
		st, err := tx.LockAgent(ctx, agentID)
		if err != nil {
			return err
		}
		eff, err := tx.LockEffect(ctx, req.EffectID)
		if err != nil {
			return err
		}
		if eff.AgentID != agentID {
			return fmt.Errorf("effect %s: %w", req.EffectID, ports.ErrNotFound)
		}
		if eff.Kind != effect.KindTool {
			return fmt.Errorf("%w: only tool effects pause an agent; %s is %s", ErrInvalidState, eff.ID, eff.Kind)
		}
		if st.Status != agent.StatusPaused || eff.Status != effect.StatusUnknown {
			return fmt.Errorf("%w: agent is %s and effect is %s", ErrInvalidState, st.Status, eff.Status)
		}
		now := c.Clock.Now()
		result := req.Result
		if len(result) == 0 {
			result = json.RawMessage(`null`)
		}
		// Same shape as a dispatched tool receipt, plus the operator's note.
		// Reconciliation cannot produce artifacts.
		result, _ = json.Marshal(map[string]any{"output": result, "artifacts": []any{}, "reconciled": true, "note": req.Note})
		rc := ports.Receipt{ID: c.IDs.NewID("rc"), EffectID: eff.ID, Source: ports.SourceReconciliation, ActorID: owner,
			Outcome: req.Outcome, Result: result, CreatedAt: now}
		if req.Outcome == effect.OutcomeDefinitelyFailed {
			rc.ErrorCode = "reconciled_failed"
		}
		if err := tx.InsertReceipt(ctx, rc); err != nil {
			return err
		}
		if err := tx.SetEffectStatus(ctx, eff.ID, effect.StatusUnknown, req.Outcome.Status(), now); err != nil {
			return err
		}
		d, err := agent.Decide(st, agent.Resume{EffectID: eff.ID, ReceiptID: rc.ID, Outcome: req.Outcome},
			agent.Env{Now: now, IDs: c.IDs, CommandID: rc.ID})
		if err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidState, err)
		}
		out, err = c.Journal.Commit(ctx, tx, sw, st, d, now)
		return err
	})
	return out, err
}
