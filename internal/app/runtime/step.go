package runtime

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/phucledien/ong/internal/app/journal"
	"github.com/phucledien/ong/internal/app/ports"
	"github.com/phucledien/ong/internal/domain/agent"
	"github.com/phucledien/ong/internal/domain/effect"
)

// handleStep runs one bounded activation: commit agent.activated, load the
// pending input outside any transaction, decide, then commit the decision
// and complete the work item atomically.
func (w *Worker) handleStep(ctx context.Context, l ports.Lease) error {
	var active agent.State
	skip := false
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
		if errors.Is(err, agent.ErrTerminal) {
			skip = true // nothing to do for a terminal agent
			return tx.CompleteWork(ctx, l)
		}
		if err != nil {
			return err
		}
		active, err = journal.Commit(ctx, tx, w.IDs, sw, st, d, now)
		return err
	})
	if err != nil || skip {
		return err
	}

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
		if st.Version != active.Version {
			return fmt.Errorf("%w: agent moved from version %d to %d during activation", ports.ErrVersionConflict, active.Version, st.Version)
		}
		now := w.Clock.Now()
		d, err := agent.Decide(st, cmd, w.env(now, l.WorkItemID))
		if err != nil {
			return err
		}
		if _, err := journal.Commit(ctx, tx, w.IDs, sw, st, d, now); err != nil {
			return err
		}
		return tx.CompleteWork(ctx, l)
	})
}

func (w *Worker) env(now time.Time, commandID string) agent.Env {
	return agent.Env{Now: now, IDs: w.IDs, CommandID: commandID}
}
