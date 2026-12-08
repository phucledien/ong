package integration

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/phucledien/ong/internal/app/commands"
	"github.com/phucledien/ong/internal/app/ports"
	"github.com/phucledien/ong/internal/domain/agent"
	"github.com/phucledien/ong/internal/domain/effect"
)

func (e *env) waitCount(want int, sql string, args ...any) {
	e.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if e.count(sql, args...) == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.t.Fatalf("%s never reached %d (now %d)", sql, want, e.count(sql, args...))
}

func (e *env) replayMatches(agentID string) {
	e.t.Helper()
	ctx := context.Background()
	events, err := e.store.Journal(ctx, agentID)
	if err != nil {
		e.t.Fatal(err)
	}
	replayed, err := agent.Replay(events)
	if err != nil {
		e.t.Fatal(err)
	}
	stored, _ := e.store.Agent(ctx, agentID)
	rj, _ := json.Marshal(replayed)
	sj, _ := json.Marshal(stored)
	if string(rj) != string(sj) {
		e.t.Fatalf("replay differs\nreplay %s\nstored %s", rj, sj)
	}
}

// TestCancelledAgentLateReceipt: cancel while the provider call is in
// flight. The call finishes; its receipt and usage are recorded, and the
// agent stays cancelled.
func TestCancelledAgentLateReceipt(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	sw := e.createSwarm(goal, "slow-model", "")
	e.startWorker()
	e.waitCount(1, `SELECT count(*) FROM effect_intents WHERE swarm_id = $1 AND status = 'dispatch_started'`, sw.ID)
	got, err := e.control.CancelSwarm(ctx, "local", sw.ID, "operator stop")
	if err != nil || got.Status != "cancelled" {
		t.Fatalf("cancel: %v %v", got.Status, err)
	}
	e.waitCount(1, `SELECT count(*) FROM effect_receipts r JOIN effect_intents i ON i.id = r.effect_id
		WHERE i.swarm_id = $1 AND r.outcome = 'succeeded' AND r.usage IS NOT NULL`, sw.ID)
	st, _ := e.store.Agent(ctx, sw.RootAgentID)
	if st.Status != agent.StatusCancelled || *st.FailureCode != "cancelled" {
		t.Fatalf("agent %s after late receipt", st.Status)
	}
	if n := e.count(`SELECT count(*) FROM work_items WHERE swarm_id = $1 AND state <> 'done'`, sw.ID); n != 0 {
		t.Fatalf("%d open work items after cancel", n)
	}
	last := e.count(`SELECT count(*) FROM agent_events WHERE agent_id = $1 AND seq = (SELECT max(seq) FROM agent_events WHERE agent_id = $1) AND event_type = 'agent.cancelled'`, sw.RootAgentID)
	if last != 1 {
		t.Fatal("an event was appended after agent.cancelled")
	}
	e.replayMatches(sw.RootAgentID)
}

// A cancelled swarm stays cancelled: queued work is closed, the worker finds
// nothing to run, and neither cancel nor resume can bring it back.
func TestTerminalAgentNotResurrected(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	sw := e.createSwarm(goal, "scripted-single", "")
	for range 2 { // the second cancel is an idempotent no-op
		got, err := e.control.CancelSwarm(ctx, "local", sw.ID, "")
		if err != nil || got.Status != "cancelled" {
			t.Fatalf("cancel: %v %v", got.Status, err)
		}
	}
	if n := e.count(`SELECT count(*) FROM agent_events WHERE event_type = 'agent.cancelled'`); n != 1 {
		t.Fatalf("%d cancel events", n)
	}
	if n := e.count(`SELECT count(*) FROM work_items WHERE state <> 'done'`); n != 0 {
		t.Fatalf("%d open work items", n)
	}
	events := e.count(`SELECT count(*) FROM agent_events`)
	e.startWorker()
	e.waitCount(0, `SELECT count(*) FROM work_items WHERE state <> 'done'`)
	if n := e.count(`SELECT count(*) FROM agent_events`); n != events {
		t.Fatal("worker changed a cancelled agent")
	}
	_, err := e.control.ResumeAgent(ctx, "local", sw.RootAgentID, commands.ResumeRequest{EffectID: "ef_x", Outcome: effect.OutcomeSucceeded})
	if !errors.Is(err, ports.ErrNotFound) && !errors.Is(err, commands.ErrInvalidState) {
		t.Fatalf("resume of cancelled agent: %v", err)
	}
	e.replayMatches(sw.RootAgentID)

	// Completed swarms cannot be cancelled.
	done := e.createSwarm(goal, "scripted-single", "")
	e.waitTerminal(done.ID)
	if _, err := e.control.CancelSwarm(ctx, "local", done.ID, ""); !errors.Is(err, commands.ErrInvalidState) {
		t.Fatalf("cancel completed: %v", err)
	}
	// Another owner sees nothing.
	if _, err := e.control.CancelSwarm(ctx, "mallory", done.ID, ""); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("cross-owner cancel: %v", err)
	}
}
