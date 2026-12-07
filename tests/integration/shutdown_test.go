package integration

import (
	"context"
	"sync"
	"testing"
	"time"
)

// A model call still running when the shutdown grace expires is abandoned
// without a receipt: the effect stays dispatch_started (possibly sent) and
// nothing is marked as succeeded or failed.
func TestShutdownLeavesInFlightEffectDurable(t *testing.T) {
	e := newEnv(t)
	e.worker.Cfg.ShutdownGrace = 200 * time.Millisecond
	sw := e.createSwarm(goal, "slow-model", "")
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Go(func() { e.worker.Run(ctx) })

	deadline := time.Now().Add(10 * time.Second)
	for e.count(`SELECT count(*) FROM effect_intents WHERE status = 'dispatch_started'`) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("effect never dispatched")
		}
		time.Sleep(10 * time.Millisecond)
	}
	start := time.Now()
	cancel()
	wg.Wait()
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("shutdown took %s", d)
	}
	if n := e.count(`SELECT count(*) FROM effect_intents WHERE status = 'dispatch_started'`); n != 1 {
		t.Fatalf("dispatch_started effects = %d", n)
	}
	if n := e.count(`SELECT count(*) FROM effect_receipts`); n != 0 {
		t.Fatalf("%d receipts recorded for an abandoned call", n)
	}
	if n := e.count(`SELECT count(*) FROM effect_attempts WHERE status = 'started'`); n != 1 {
		t.Fatalf("started attempts = %d", n)
	}
	st, _ := e.store.Agent(context.Background(), sw.RootAgentID)
	if st.Status != "waiting_model" {
		t.Fatalf("agent %s", st.Status)
	}
}
