package runtime

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/phucledien/ong/internal/app/ports"
	"github.com/phucledien/ong/internal/domain/agent"
	"github.com/phucledien/ong/internal/domain/effect"
)

// expire ends every live lease now, as if its worker had died, and runs the
// reaper once.
func (r *rig) expire() {
	r.t.Helper()
	ctx := context.Background()
	if _, err := r.store.Pool().Exec(ctx, `UPDATE work_items SET lease_until = clock_timestamp() - interval '1 second' WHERE state = 'leased'`); err != nil {
		r.t.Fatal(err)
	}
	if _, err := r.store.RequeueExpired(ctx, 100); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) agent() agent.State {
	r.t.Helper()
	st, err := r.store.Agent(context.Background(), r.swarm.RootAgentID)
	if err != nil {
		r.t.Fatal(err)
	}
	return st
}

// crashAfterMarker claims an effect and commits its attempt marker, then
// "dies": the lease expires and the reaper requeues the item.
func (r *rig) crashAfterMarker(kind ports.WorkKind) (ports.Lease, dispatch) {
	r.t.Helper()
	l := r.claim(kind)
	d, run, err := r.w.beginDispatch(context.Background(), l)
	if err != nil || !run {
		r.t.Fatalf("beginDispatch: run=%v err=%v", run, err)
	}
	r.expire()
	return l, d
}

// A model call is safe to repeat: after the worker died with the marker
// committed, the next claimer abandons the old attempt and invokes again with
// the same operation ID. A stale commit from the dead worker is rejected.
func TestExpiredLeaseRejectsStaleCommit(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.step()
	stale, staleDispatch := r.crashAfterMarker(ports.WorkModelInvoke)
	if err := r.effect(ports.WorkModelInvoke); err != nil {
		t.Fatal(err)
	}
	err := r.w.commitOutcome(ctx, stale, staleDispatch, outcome{kind: effect.OutcomeSucceeded, result: []byte(`{}`)})
	if !errors.Is(err, ports.ErrStaleLease) {
		t.Fatalf("stale commit: %v", err)
	}
	if n := r.count(`SELECT count(*) FROM effect_receipts`); n != 1 {
		t.Fatalf("receipts = %d", n)
	}
	if got := r.count(`SELECT count(*) FROM effect_attempts WHERE status = 'abandoned' AND outcome = 'unknown' AND error_code = 'lease_expired'`); got != 1 {
		t.Fatalf("abandoned attempts = %d", got)
	}
	if got := r.count(`SELECT max(attempt_no) FROM effect_attempts`); got != 2 {
		t.Fatalf("attempts = %d", got)
	}
	if st := r.agent(); st.Status != agent.StatusReady {
		t.Fatalf("agent %s", st.Status)
	}
	r.step()
	if st := r.agent(); st.Status != agent.StatusWaitingTool {
		t.Fatalf("agent %s after model output", st.Status)
	}
}

// A non-idempotent write whose dispatch may have happened is never repeated:
// the effect becomes unknown and the agent pauses on it.
func TestUncertainWriteIsNotRetried(t *testing.T) {
	r := newRig(t)
	r.step()
	if err := r.effect(ports.WorkModelInvoke); err != nil {
		t.Fatal(err)
	}
	r.step() // waiting_tool
	if _, err := r.store.Pool().Exec(context.Background(), `UPDATE effect_intents SET safety_class = 'non_idempotent_write' WHERE kind = 'tool.invoke'`); err != nil {
		t.Fatal(err)
	}
	r.crashAfterMarker(ports.WorkToolInvoke)
	if err := r.effect(ports.WorkToolInvoke); err != nil {
		t.Fatal(err)
	}
	if n := r.count(`SELECT count(*) FROM effect_attempts WHERE effect_id IN (SELECT id FROM effect_intents WHERE kind = 'tool.invoke')`); n != 1 {
		t.Fatalf("tool attempts = %d, want 1 (no re-invoke)", n)
	}
	if n := r.count(`SELECT count(*) FROM effect_receipts WHERE outcome = 'unknown' AND error_code = 'uncertain_dispatch'`); n != 1 {
		t.Fatalf("unknown receipts = %d", n)
	}
	if n := r.count(`SELECT count(*) FROM artifacts`); n != 0 {
		t.Fatal("tool ran again")
	}
	st := r.agent()
	if st.Status != agent.StatusPaused || st.UnresolvedEffect == nil {
		t.Fatalf("agent %s unresolved=%v", st.Status, st.UnresolvedEffect)
	}
}

// Redelivering finished work changes nothing: no second receipt, no
// second activation, no new events.
func TestDuplicateDeliveryNotDoubleCommitted(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.step()
	if err := r.effect(ports.WorkModelInvoke); err != nil {
		t.Fatal(err)
	}
	events := r.count(`SELECT count(*) FROM agent_events`)
	// Redeliver the finished model item. (A duplicate step cannot be queued:
	// work_items_one_active_step allows one open step per agent.)
	if _, err := r.store.Pool().Exec(ctx, `UPDATE work_items SET state = 'ready', completed_at = NULL WHERE kind = 'model.invoke'`); err != nil {
		t.Fatal(err)
	}
	if err := r.effect(ports.WorkModelInvoke); err != nil {
		t.Fatal(err)
	}
	if n := r.count(`SELECT count(*) FROM effect_receipts`); n != 1 {
		t.Fatalf("receipts = %d", n)
	}
	if n := r.count(`SELECT count(*) FROM agent_events`); n != events {
		t.Fatalf("events %d -> %d", events, n)
	}
	r.step()
	if st := r.agent(); st.Status != agent.StatusWaitingTool {
		t.Fatalf("agent %s", st.Status)
	}
	// A stale activation (an old step item redelivered after the agent moved
	// on) is dropped without events.
	events = r.count(`SELECT count(*) FROM agent_events`)
	if _, err := r.store.Pool().Exec(ctx, `UPDATE work_items SET state = 'ready', completed_at = NULL
		WHERE id = (SELECT id FROM work_items WHERE kind = 'agent.step' ORDER BY created_at LIMIT 1)`); err != nil {
		t.Fatal(err)
	}
	r.step()
	if n := r.count(`SELECT count(*) FROM agent_events`); n != events {
		t.Fatalf("stale activation added events: %d -> %d", events, n)
	}
}

// A worker that dies after committing agent.activated loses nothing: the
// reclaimed step (same item, higher fence) takes over the activation, and
// the dead worker's decision is rejected.
func TestActivationTakeoverAfterCrash(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	dead := r.claim(ports.WorkAgentStep)
	active, run, err := r.w.activate(ctx, dead)
	if err != nil || !run {
		t.Fatal(run, err)
	}
	r.expire()
	r.step()
	st := r.agent()
	if st.Status != agent.StatusWaitingModel || st.Steps != 2 {
		t.Fatalf("after takeover: %s steps=%d", st.Status, st.Steps)
	}
	if err := r.w.decide(ctx, dead, active); !errors.Is(err, ports.ErrStaleLease) {
		t.Fatalf("dead worker decide: %v", err)
	}
	if n := r.count(`SELECT count(*) FROM effect_intents`); n != 1 {
		t.Fatalf("effects = %d", n)
	}
}

// Transient failures are retried with persisted backoff under the same
// operation ID; only the final outcome gets a receipt.
func TestTransientModelFailureRetries(t *testing.T) {
	r := newRigWith(t, "transient-model")
	r.step()
	for i := 0; i < 3; i++ {
		l := r.waitClaim(ports.WorkModelInvoke)
		if err := r.w.handleEffect(context.Background(), l); err != nil {
			t.Fatal(err)
		}
	}
	if n := r.count(`SELECT count(*) FROM effect_attempts WHERE outcome = 'retry_scheduled' AND error_code = 'transient'`); n != 2 {
		t.Fatalf("retried attempts = %d", n)
	}
	if n := r.count(`SELECT count(*) FROM effect_receipts`); n != 1 {
		t.Fatalf("receipts = %d", n)
	}
	if n := r.count(`SELECT count(DISTINCT operation_id) FROM effect_intents`); n != 1 {
		t.Fatal("operation id changed")
	}
	if st := r.agent(); st.Status != agent.StatusReady {
		t.Fatalf("agent %s", st.Status)
	}
}

// Retries are bounded: a provider that always rate-limits ends in a
// definite failure after max attempts.
func TestRetriesAreBounded(t *testing.T) {
	r := newRigWith(t, "rate-limited")
	r.step()
	for i := 0; i < r.w.Cfg.MaxEffectAttempts; i++ {
		if err := r.w.handleEffect(context.Background(), r.waitClaim(ports.WorkModelInvoke)); err != nil {
			t.Fatal(err)
		}
	}
	if n := r.count(`SELECT count(*) FROM effect_receipts WHERE outcome = 'definitely_failed' AND error_code = 'rate_limited'`); n != 1 {
		t.Fatalf("final receipts = %d", n)
	}
	if n := r.count(`SELECT count(*) FROM work_items WHERE state <> 'done' AND kind <> 'agent.step'`); n != 0 {
		t.Fatalf("%d open work items", n)
	}
	r.step()
	if st := r.agent(); st.Status != agent.StatusFailed {
		t.Fatalf("agent %s", st.Status)
	}
}

// waitClaim claims one item, waiting for a backoff to elapse.
func (r *rig) waitClaim(kind ports.WorkKind) ports.Lease {
	r.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		ls, err := r.store.ClaimWork(context.Background(), ports.ClaimRequest{Kinds: []ports.WorkKind{kind}, Owner: "w1", Limit: 1, LeaseDuration: time.Minute})
		if err != nil {
			r.t.Fatal(err)
		}
		if len(ls) == 1 {
			return ls[0]
		}
		time.Sleep(5 * time.Millisecond)
	}
	r.t.Fatalf("no %s work became available", kind)
	return ports.Lease{}
}
