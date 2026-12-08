// Package journal commits an agent decision: it folds the proposed events,
// persists the projection, appends the journal and stream, records effect
// intents with their work items, schedules the next activation and updates
// the swarm. All of it happens inside the caller's transaction.
package journal

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/phucledien/ong/internal/app/ports"
	"github.com/phucledien/ong/internal/domain/agent"
	"github.com/phucledien/ong/internal/domain/effect"
	"github.com/phucledien/ong/internal/domain/swarm"
)

// Committer commits decisions. SnapshotEvery > 0 stores a projection
// snapshot each time the version crosses a multiple of it.
type Committer struct {
	IDs           ports.IDGenerator
	SnapshotEvery int64
}

// Commit applies d to prev inside tx and returns the new state. sw must be
// the locked swarm row. A brand-new agent (prev does not exist) is inserted.
func (c *Committer) Commit(ctx context.Context, tx ports.Tx, sw ports.SwarmRecord, prev agent.State, d agent.Decision, now time.Time) (agent.State, error) {
	ids := c.IDs
	if len(d.Events) == 0 {
		return prev, fmt.Errorf("journal: empty decision")
	}
	entries := make([]ports.JournalEntry, len(d.Events))
	next := prev
	for i, e := range d.Events {
		var err error
		if next, err = agent.Apply(next, e); err != nil {
			return prev, err
		}
		entries[i] = ports.JournalEntry{Event: e, StatusAfter: next.Status}
	}
	if next.SwarmID != sw.ID {
		return prev, fmt.Errorf("journal: agent %s belongs to swarm %s, not %s", next.ID, next.SwarmID, sw.ID)
	}
	var err error
	if prev.Exists() {
		err = tx.UpdateAgent(ctx, next, prev.Version)
	} else {
		err = tx.InsertAgent(ctx, next)
	}
	if err != nil {
		return prev, err
	}
	if err := tx.AppendAgentEvents(ctx, sw.ID, entries); err != nil {
		return prev, err
	}
	if n := c.SnapshotEvery; n > 0 && next.Version/n > prev.Version/n {
		if err := tx.SaveSnapshot(ctx, next, now); err != nil {
			return prev, err
		}
	}
	for _, in := range d.Effects {
		if err := tx.InsertEffect(ctx, in, now); err != nil {
			return prev, err
		}
		kind := ports.WorkModelInvoke
		if in.Kind == effect.KindTool {
			kind = ports.WorkToolInvoke
		}
		if err := tx.Enqueue(ctx, ports.WorkItem{
			ID: ids.NewID("wi"), LogicalKey: "effect:" + in.ID, Kind: kind,
			SwarmID: sw.ID, AgentID: in.AgentID, EffectID: in.ID,
		}, now); err != nil {
			return prev, err
		}
	}
	if next.Status == agent.StatusReady {
		// The logical key includes the version, so each wake-up is a distinct
		// activation and a replayed commit cannot enqueue it twice.
		if err := tx.Enqueue(ctx, ports.WorkItem{
			ID: ids.NewID("wi"), LogicalKey: fmt.Sprintf("step:%s:%d", next.ID, next.Version), Kind: ports.WorkAgentStep,
			SwarmID: sw.ID, AgentID: string(next.ID),
		}, now); err != nil {
			return prev, err
		}
	}
	if string(next.ID) == sw.RootAgentID {
		if st, changed := swarm.StatusAfterRootAgent(next.Status); changed && st != sw.Status {
			if err := tx.SetSwarmStatus(ctx, sw.ID, st, now); err != nil {
				return prev, err
			}
			typ := map[swarm.Status]string{swarm.StatusCompleted: swarm.EventCompleted, swarm.StatusFailed: swarm.EventFailed, swarm.StatusCancelled: swarm.EventCancelled}[st]
			payload, _ := json.Marshal(map[string]any{"status": st, "root_agent_id": sw.RootAgentID, "result_ref": next.ResultRef, "failure_code": next.FailureCode})
			if err := tx.AppendSwarmEvent(ctx, ports.SwarmEvent{SwarmID: sw.ID, Type: typ, AggregateType: "swarm", AggregateID: sw.ID, Payload: payload, CreatedAt: now}); err != nil {
				return prev, err
			}
		}
	}
	return next, nil
}
