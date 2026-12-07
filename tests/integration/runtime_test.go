package integration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/phucledien/ong/internal/adapters/postgres"
	"github.com/phucledien/ong/internal/app/commands"
	"github.com/phucledien/ong/internal/app/ports"
	"github.com/phucledien/ong/internal/domain/agent"
	"github.com/phucledien/ong/internal/testutil/pgtest"
)

const goal = "Analyze two sample documents and synthesize findings"

var happyJournal = []agent.EventType{
	agent.EventCreated, agent.EventScheduled,
	agent.EventActivated, agent.EventModelRequested, agent.EventModelCompleted,
	agent.EventActivated, agent.EventToolRequested, agent.EventToolCompleted,
	agent.EventActivated, agent.EventModelRequested, agent.EventModelCompleted,
	agent.EventActivated, agent.EventCompleted,
}

// TestScriptedAgentCompletes: create swarm -> scripted model -> tool ->
// model -> accepted output, then check journal, artifact, receipts, queue
// and stream.
func TestScriptedAgentCompletes(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	sw := e.createSwarm(goal, "scripted-single", "")
	e.startWorker()
	done := e.waitTerminal(sw.ID)
	if done.Status != "completed" {
		t.Fatalf("swarm status %s", done.Status)
	}

	st, err := e.store.Agent(ctx, sw.RootAgentID)
	if err != nil {
		t.Fatal(err)
	}
	if st.Status != agent.StatusCompleted || st.ResultRef == nil || st.Version != int64(len(happyJournal)) {
		t.Fatalf("agent %+v", st)
	}

	journal, err := e.store.Journal(ctx, sw.RootAgentID)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]agent.EventType, len(journal))
	for i, ev := range journal {
		got[i] = ev.Type
	}
	if !reflect.DeepEqual(got, happyJournal) {
		t.Fatalf("journal\n got %v\nwant %v", got, happyJournal)
	}

	// The accepted artifact holds the tool's real output.
	a, err := e.store.Artifact(ctx, "local", *st.ResultRef)
	if err != nil {
		t.Fatal(err)
	}
	r, err := e.artifacts.Open(ctx, a.StorageKey)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(r)
	r.Close()
	sum := sha256.Sum256(body)
	if string(body) != strings.ToUpper(goal) || hex.EncodeToString(sum[:]) != a.SHA256 || a.Size != int64(len(body)) {
		t.Fatalf("artifact %+v body %q", a, body)
	}

	// Three effects (model, tool, model), each with one attempt and one receipt.
	if n := e.count(`SELECT count(*) FROM effect_intents WHERE agent_id = $1 AND status = 'succeeded'`, sw.RootAgentID); n != 3 {
		t.Fatalf("succeeded effects = %d", n)
	}
	if n := e.count(`SELECT count(*) FROM effect_attempts WHERE status = 'finished'`); n != 3 {
		t.Fatalf("finished attempts = %d", n)
	}
	if n := e.count(`SELECT count(*) FROM effect_receipts WHERE outcome = 'succeeded'`); n != 3 {
		t.Fatalf("receipts = %d", n)
	}
	var usage []int64
	rows, _ := e.pool.Query(ctx, `SELECT (r.usage->>'input_tokens')::bigint FROM effect_receipts r JOIN effect_intents e ON e.id = r.effect_id
		WHERE e.kind = 'model.invoke' ORDER BY e.operation_id`)
	for rows.Next() {
		var n int64
		rows.Scan(&n)
		usage = append(usage, n)
	}
	if !reflect.DeepEqual(usage, []int64{120, 180}) {
		t.Fatalf("model usage %v", usage)
	}

	// Queue drained: 4 activations + 3 effects, all done.
	if n := e.count(`SELECT count(*) FROM work_items WHERE state = 'done'`); n != 7 {
		t.Fatalf("done work items = %d", n)
	}
	if n := e.count(`SELECT count(*) FROM work_items WHERE state <> 'done'`); n != 0 {
		t.Fatalf("%d work items left", n)
	}

	// Stream: swarm.created, 13 agent events, swarm.completed, contiguous cursors.
	evs, err := e.store.SwarmEventsAfter(ctx, "local", sw.ID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != len(happyJournal)+2 || evs[0].Type != "swarm.created" || evs[len(evs)-1].Type != "swarm.completed" {
		t.Fatalf("stream has %d events", len(evs))
	}
	for i, ev := range evs {
		if ev.Cursor != int64(i+1) {
			t.Fatalf("cursor gap at %d: %d", i, ev.Cursor)
		}
	}
	if done.EventCursor != int64(len(evs)) {
		t.Fatalf("swarm cursor %d, stream %d", done.EventCursor, len(evs))
	}
}

// TestReplayMatchesProjection: replaying the stored journal rebuilds exactly
// the stored projection, for success and failure paths. Replay touches only
// the decoded events: the domain package performs no I/O.
func TestReplayMatchesProjection(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	var ids []string
	for _, f := range []string{"scripted-single", "ungranted-tool", "unproduced-artifact", "provider-error"} {
		ids = append(ids, e.createSwarm(goal+" "+f, f, "").ID)
	}
	e.startWorker()
	for _, id := range ids {
		sw := e.waitTerminal(id)
		journal, err := e.store.Journal(ctx, sw.RootAgentID)
		if err != nil {
			t.Fatal(err)
		}
		replayed, err := agent.Replay(journal)
		if err != nil {
			t.Fatal(err)
		}
		stored, err := e.store.Agent(ctx, sw.RootAgentID)
		if err != nil {
			t.Fatal(err)
		}
		rj, _ := json.Marshal(replayed)
		sj, _ := json.Marshal(stored)
		if string(rj) != string(sj) {
			t.Fatalf("%s: replay differs from projection\nreplay %s\nstored %s", id, rj, sj)
		}
	}
}

func TestFailurePaths(t *testing.T) {
	e := newEnv(t)
	cases := map[string]string{
		"ungranted-tool":      agent.FailPolicyDenied,
		"unproduced-artifact": agent.FailOutputContractViolated,
		"provider-error":      agent.FailModelFailed,
	}
	ids := map[string]string{}
	for f := range cases {
		ids[f] = e.createSwarm(goal, f, "").ID
	}
	e.startWorker()
	for f, code := range cases {
		sw := e.waitTerminal(ids[f])
		st, _ := e.store.Agent(context.Background(), sw.RootAgentID)
		if sw.Status != "failed" || st.Status != agent.StatusFailed || st.FailureCode == nil || *st.FailureCode != code {
			t.Errorf("%s: swarm %s agent %s code %v, want %s", f, sw.Status, st.Status, st.FailureCode, code)
		}
	}
	// A denied tool is never dispatched: no tool effect exists at all.
	if n := e.count(`SELECT count(*) FROM effect_intents WHERE kind = 'tool.invoke'`); n != 0 {
		t.Fatalf("%d tool effects created", n)
	}
	if n := e.count(`SELECT count(*) FROM effect_receipts WHERE outcome = 'definitely_failed' AND error_code = 'invalid_request'`); n != 1 {
		t.Fatalf("provider-error receipts = %d", n)
	}
	if e.blobCount() != 0 {
		t.Fatal("failure paths produced artifacts")
	}
}

// TestCreateIdempotency: concurrent creates with one key and payload yield
// one swarm; the same key with a different payload conflicts.
func TestCreateIdempotency(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	req := commands.CreateSwarmRequest{Goal: goal, Template: "scripted-single"}
	const n = 16
	results := make([]commands.Result, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Go(func() {
			<-start
			results[i], errs[i] = e.create.Execute(ctx, "local", "same-key", req)
		})
	}
	close(start)
	wg.Wait()
	created := 0
	for i := range n {
		if errs[i] != nil {
			t.Fatalf("create %d: %v", i, errs[i])
		}
		if results[i].Swarm.ID != results[0].Swarm.ID {
			t.Fatalf("different swarms: %s vs %s", results[i].Swarm.ID, results[0].Swarm.ID)
		}
		if !results[i].Replayed {
			created++
		}
	}
	if created != 1 {
		t.Fatalf("%d creates were not replays", created)
	}
	if c := e.count(`SELECT count(*) FROM swarms`); c != 1 {
		t.Fatalf("%d swarms", c)
	}
	if c := e.count(`SELECT count(*) FROM work_items`); c != 1 {
		t.Fatalf("%d work items", c)
	}

	other := req
	other.Goal = "a different goal"
	if _, err := e.create.Execute(ctx, "local", "same-key", other); !errors.Is(err, ports.ErrIdempotencyConflict) {
		t.Fatalf("different payload: %v", err)
	}
	// The key is per owner: another owner may reuse it.
	if res, err := e.create.Execute(ctx, "someone-else", "same-key", req); err != nil || res.Replayed {
		t.Fatalf("other owner: %+v %v", res, err)
	}
	if c := e.count(`SELECT count(*) FROM swarms`); c != 2 {
		t.Fatalf("%d swarms after conflict", c)
	}
}

// TestLeaseFencing: a claimed item is invisible to other claimers, and a
// commit with a stale fence or another owner is rejected.
func TestLeaseFencing(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.createSwarm(goal, "", "")
	req := ports.ClaimRequest{Kinds: []ports.WorkKind{ports.WorkAgentStep}, Owner: "a", Limit: 5, LeaseDuration: time.Minute}
	leases, err := e.store.ClaimWork(ctx, req)
	if err != nil || len(leases) != 1 || leases[0].Fence != 1 {
		t.Fatalf("claim: %+v %v", leases, err)
	}
	req.Owner = "b"
	if again, _ := e.store.ClaimWork(ctx, req); len(again) != 0 {
		t.Fatalf("leased item claimed twice: %+v", again)
	}
	l := leases[0]
	for name, bad := range map[string]ports.Lease{
		"old fence":   func() ports.Lease { x := l; x.Fence = 0; return x }(),
		"other owner": func() ports.Lease { x := l; x.Owner = "b"; return x }(),
	} {
		err := e.store.WithTx(ctx, func(ctx context.Context, tx ports.Tx) error { return tx.CheckLease(ctx, bad) })
		if !errors.Is(err, ports.ErrStaleLease) {
			t.Errorf("%s: %v", name, err)
		}
		err = e.store.WithTx(ctx, func(ctx context.Context, tx ports.Tx) error { return tx.CompleteWork(ctx, bad) })
		if !errors.Is(err, ports.ErrStaleLease) {
			t.Errorf("%s complete: %v", name, err)
		}
	}
	// An expired lease is stale even for its owner (database time).
	if _, err := e.pool.Exec(ctx, `UPDATE work_items SET lease_until = clock_timestamp() - interval '1 second' WHERE id = $1`, l.WorkItemID); err != nil {
		t.Fatal(err)
	}
	err = e.store.WithTx(ctx, func(ctx context.Context, tx ports.Tx) error { return tx.CheckLease(ctx, l) })
	if !errors.Is(err, ports.ErrStaleLease) {
		t.Fatalf("expired lease accepted: %v", err)
	}
}

func TestJournalIsAppendOnly(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	sw := e.createSwarm(goal, "", "")
	for _, sql := range []string{
		`UPDATE agent_events SET event_type = 'x' WHERE agent_id = $1`,
		`DELETE FROM agent_events WHERE agent_id = $1`,
	} {
		if _, err := e.pool.Exec(ctx, sql, sw.RootAgentID); err == nil || !strings.Contains(err.Error(), "append-only") {
			t.Errorf("%s: %v", sql, err)
		}
	}
	if _, err := e.pool.Exec(ctx, `DELETE FROM swarm_events WHERE swarm_id = $1`, sw.ID); err == nil {
		t.Error("swarm_events delete allowed")
	}
}

func TestMigrations(t *testing.T) {
	pool, _ := pgtest.Schema(t) // already migrated once
	ctx := context.Background()
	applied, err := postgres.Migrate(ctx, pool)
	if err != nil || len(applied) != 0 {
		t.Fatalf("second run applied %v (%v)", applied, err)
	}
	if v, _ := postgres.SchemaVersion(ctx, pool); v != postgres.LatestVersion() {
		t.Fatalf("version %d", v)
	}
	if err := postgres.New(pool).Ready(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE schema_migrations SET checksum = 'edited' WHERE version = 1`); err != nil {
		t.Fatal(err)
	}
	if _, err := postgres.Migrate(ctx, pool); err == nil || !strings.Contains(err.Error(), "never edit") {
		t.Fatalf("edited migration accepted: %v", err)
	}
}
