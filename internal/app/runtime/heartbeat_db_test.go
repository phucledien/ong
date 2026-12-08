package runtime

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/phucledien/ong/internal/app/ports"
)

// A call longer than the lease still commits: the heartbeat renews it.
func TestHeartbeatKeepsLongCallLeased(t *testing.T) {
	r := newRigWith(t, "slow-model") // 5s model call
	r.w.Cfg.LeaseDuration, r.w.Cfg.HeartbeatInterval = time.Second, 200*time.Millisecond
	r.step()
	ls, err := r.store.ClaimWork(context.Background(), ports.ClaimRequest{Kinds: []ports.WorkKind{ports.WorkModelInvoke}, Owner: "w1", Limit: 1, LeaseDuration: time.Second})
	if err != nil || len(ls) != 1 {
		t.Fatal(ls, err)
	}
	if err := r.w.handleEffect(context.Background(), ls[0]); err != nil {
		t.Fatal(err)
	}
	if n := r.count(`SELECT count(*) FROM effect_receipts WHERE outcome = 'succeeded'`); n != 1 {
		t.Fatalf("receipts = %d", n)
	}
}

// When the heartbeat finds the lease gone (another worker took the item), the
// call is cancelled and nothing is recorded by this worker.
func TestLostLeaseCancelsCallAndRecordsNothing(t *testing.T) {
	r := newRigWith(t, "slow-model")
	r.w.Cfg.HeartbeatInterval = 50 * time.Millisecond
	r.step()
	l := r.claim(ports.WorkModelInvoke)
	go func() {
		time.Sleep(150 * time.Millisecond)
		// Simulate a takeover: the item now belongs to a newer fence.
		_, _ = r.store.Pool().Exec(context.Background(), `UPDATE work_items SET fence = fence + 1 WHERE id = $1`, l.WorkItemID)
	}()
	start := time.Now()
	err := r.w.handleEffect(context.Background(), l)
	if !errors.Is(err, errLeaseLost) {
		t.Fatalf("err = %v", err)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatal("call was not cancelled when the lease was lost")
	}
	if n := r.count(`SELECT count(*) FROM effect_receipts`); n != 0 {
		t.Fatalf("receipts = %d", n)
	}
	if n := r.count(`SELECT count(*) FROM effect_attempts WHERE status = 'started'`); n != 1 {
		t.Fatal("attempt marker should stay open for the next owner to judge")
	}
}
