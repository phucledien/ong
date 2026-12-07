package runtime

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/phucledien/ong/internal/app/ports"
	"github.com/phucledien/ong/internal/domain/agent"
	"github.com/phucledien/ong/internal/domain/effect"
)

// handleStep runs one bounded activation: commit agent.activated (or take
// over an activation whose lease expired), load the pending input outside any
// transaction, decide, then commit the decision and complete the work item.
func (w *Worker) handleStep(ctx context.Context, l ports.Lease) error {
	active, run, err := w.activate(ctx, l)
	if err != nil || !run {
		return err
	}
	return w.decide(ctx, l, active)
}

func (w *Worker) activate(ctx context.Context, l ports.Lease) (agent.State, bool, error) {
	var active agent.State
	run := false
	err := w.Store.WithTx(ctx, func(ctx context.Context, tx ports.Tx) error {
		sw, err := tx.LockSwarm(ctx, l.SwarmID)
		if err != nil {
			return err
		}
		st, err := tx.LockAgent(ctx, l.AgentID)
		if err != nil {
			return err
		}
		if err := tx.CheckLease(ctx, l); err != nil {
			return err
		}
		now := w.Clock.Now()
		d, err := agent.Decide(st, agent.Activate{WorkItemID: l.WorkItemID, Fence: l.Fence}, w.env(now, l.WorkItemID))
		switch {
		case errors.Is(err, agent.ErrTerminal):
			return tx.CompleteWork(ctx, l) // cancelled or finished meanwhile
		case errors.Is(err, agent.ErrInvalidTransition):
			w.Log.Warn("obsolete activation dropped", "work_item_id", l.WorkItemID, "agent_id", l.AgentID, "error", err)
			return tx.CompleteWork(ctx, l)
		case err != nil:
			return err
		}
		active, err = w.Journal.Commit(ctx, tx, sw, st, d, now)
		run = err == nil
		return err
	})
	return active, run, err
}

func (w *Worker) decide(ctx context.Context, l ports.Lease, active agent.State) error {
	cmd := agent.Step{Tools: w.Tools.SafetyClasses()}
	if in := active.Pending; in != nil {
		cmd.InputReceiptID = in.ReceiptID
		if in.Kind == agent.WaitModel && in.Outcome == effect.OutcomeSucceeded {
			r, err := w.Store.Receipt(ctx, in.ReceiptID)
			if err != nil {
				return fmt.Errorf("load model receipt: %w", err)
			}
			cmd.ModelOutput = r.Result
		}
	}
	return w.Store.WithTx(ctx, func(ctx context.Context, tx ports.Tx) error {
		sw, err := tx.LockSwarm(ctx, l.SwarmID)
		if err != nil {
			return err
		}
		st, err := tx.LockAgent(ctx, l.AgentID)
		if err != nil {
			return err
		}
		if err := tx.CheckLease(ctx, l); err != nil {
			return err
		}
		if st.Status.Terminal() {
			return tx.CompleteWork(ctx, l) // cancelled during the activation
		}
		if st.Version != active.Version {
			return fmt.Errorf("%w: agent moved from version %d to %d during activation", ports.ErrVersionConflict, active.Version, st.Version)
		}
		now := w.Clock.Now()
		d, err := agent.Decide(st, cmd, w.env(now, l.WorkItemID))
		if err != nil {
			return err
		}
		if _, err := w.Journal.Commit(ctx, tx, sw, st, d, now); err != nil {
			return err
		}
		return tx.CompleteWork(ctx, l)
	})
}

func (w *Worker) env(now time.Time, commandID string) agent.Env {
	return agent.Env{Now: now, IDs: w.IDs, CommandID: commandID}
}
