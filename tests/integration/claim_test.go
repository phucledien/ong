package integration

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/phucledien/ong/internal/app/ports"
)

// TestConcurrentClaim: many consumers on real connections race for the same
// ready items. Each item is leased to exactly one of them.
func TestConcurrentClaim(t *testing.T) {
	e := newEnv(t)
	const swarms = 40
	for i := range swarms {
		e.createSwarm(fmt.Sprintf("claim %d", i), "scripted-single", "")
	}
	var mu sync.Mutex
	owners := map[string][]string{}
	var wg sync.WaitGroup
	for c := range 8 {
		wg.Go(func() {
			owner := fmt.Sprintf("consumer-%d", c)
			for range 20 {
				ls, err := e.store.ClaimWork(context.Background(), ports.ClaimRequest{
					Kinds: []ports.WorkKind{ports.WorkAgentStep}, Owner: owner, Limit: 3, LeaseDuration: time.Minute})
				if err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				for _, l := range ls {
					owners[l.WorkItemID] = append(owners[l.WorkItemID], owner)
				}
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if len(owners) != swarms {
		t.Fatalf("claimed %d distinct items, want %d", len(owners), swarms)
	}
	for id, o := range owners {
		if len(o) != 1 {
			t.Fatalf("item %s claimed by %v", id, o)
		}
	}
}
