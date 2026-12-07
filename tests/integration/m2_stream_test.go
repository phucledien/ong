package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/phucledien/ong/internal/domain/agent"
)

// TestEventReconnect: a client reads the stream, disconnects, events are
// committed while it is away, and it reconnects from its last cursor. It
// sees every committed event exactly once, in order, with no gap.
func TestEventReconnect(t *testing.T) {
	e := newEnv(t)
	ts := e.api("local")
	sw := e.createSwarm(goal, "scripted-single", "")
	url := ts.URL + "/v1/swarms/" + sw.ID + "/events"
	first := readSSE(t, url, "", func(sseEvent) bool { return true }) // read one, hang up
	last := first[len(first)-1].ID

	e.startWorker() // commits the rest while no client is connected
	e.waitTerminal(sw.ID)
	total := e.count(`SELECT count(*) FROM swarm_events WHERE swarm_id = $1`, sw.ID)
	if int64(total) <= last {
		t.Fatalf("no events committed while disconnected (%d <= %d)", total, last)
	}
	rest := readSSE(t, url, fmt.Sprint(last), func(ev sseEvent) bool { return ev.Type == "swarm.completed" })
	seen := append(first, rest...)
	for i, ev := range seen {
		if ev.ID != int64(i+1) {
			t.Fatalf("event %d has cursor %d: gap or duplicate", i, ev.ID)
		}
	}
	if len(seen) != total {
		t.Fatalf("saw %d events, %d committed", len(seen), total)
	}
}

// TestSnapshotReplay: replay from any stored snapshot plus the events after
// it equals the projection and the full replay.
func TestSnapshotReplay(t *testing.T) {
	e := newEnv(t) // the worker's committer snapshots every 4 events
	ctx := context.Background()
	sw := e.createSwarm(goal, "scripted-single", "")
	e.startWorker()
	e.waitTerminal(sw.ID)
	stored, _ := e.store.Agent(ctx, sw.RootAgentID)
	want, _ := json.Marshal(stored)
	rows, err := e.pool.Query(ctx, `SELECT seq, state FROM agent_snapshots WHERE agent_id = $1 ORDER BY seq`, sw.RootAgentID)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for rows.Next() {
		var seq int64
		var raw []byte
		var snap agent.State
		if err := rows.Scan(&seq, &raw); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &snap); err != nil || snap.Version != seq {
			t.Fatalf("snapshot %d: %v (version %d)", seq, err, snap.Version)
		}
		after, err := e.store.JournalAfter(ctx, sw.RootAgentID, seq)
		if err != nil {
			t.Fatal(err)
		}
		got, err := agent.Evolve(snap, after)
		if err != nil {
			t.Fatalf("from snapshot %d: %v", seq, err)
		}
		if gj, _ := json.Marshal(got); string(gj) != string(want) {
			t.Fatalf("from snapshot %d:\n%s\n%s", seq, gj, want)
		}
		n++
	}
	if n < 2 {
		t.Fatalf("%d snapshots for %d events", n, stored.Version)
	}
	latest, ok, err := e.store.LatestSnapshot(ctx, sw.RootAgentID)
	if err != nil || !ok || latest.Version > stored.Version {
		t.Fatal(latest.Version, ok, err)
	}
}

// TestWaitingAgentsHoldNoGoroutines: agents waiting on a slow provider are
// rows in PostgreSQL, not goroutines. Hundreds waiting add only the bounded
// pools' goroutines.
func TestWaitingAgentsHoldNoGoroutines(t *testing.T) {
	e := newEnv(t)
	const agents = 300
	for i := range agents {
		e.createSwarm(fmt.Sprintf("wait %d", i), "slow-model", "")
	}
	runtime.GC()
	before := runtime.NumGoroutine()
	e.startWorker()
	e.waitCount(agents, `SELECT count(*) FROM agents WHERE status = 'waiting_model'`)
	time.Sleep(100 * time.Millisecond) // let claim loops settle; not used for ordering
	during := runtime.NumGoroutine()
	cfg := e.worker.Cfg
	// Pools, their claim loops, the reaper, a heartbeat per in-flight effect,
	// plus slack for the HTTP client and pgx internals.
	bound := cfg.StepConcurrency + 2*(cfg.ModelConcurrency+cfg.ToolConcurrency) + 3 + 1 + 40
	t.Logf("goroutines: %d before, %d with %d agents waiting (bound +%d)", before, during, agents, bound)
	if during-before > bound {
		t.Fatalf("%d extra goroutines for %d waiting agents", during-before, agents)
	}
}
