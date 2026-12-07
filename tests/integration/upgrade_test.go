package integration

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/phucledien/ong/internal/adapters/postgres"
	"github.com/phucledien/ong/internal/app/ports"
	"github.com/phucledien/ong/internal/domain/agent"
	"github.com/phucledien/ong/internal/ids"
	"github.com/phucledien/ong/internal/testutil/pgtest"
)

// TestUpgradeFromV1Data loads a database written by the M1 binary, migrates
// it to the latest schema, and checks that every stored projection still
// equals the replay of its journal under the current code, and that work
// queued before the upgrade runs to completion after it.
func TestUpgradeFromV1Data(t *testing.T) {
	ctx := context.Background()
	pool, _, schema := pgtest.EmptySchema(t)
	raw, err := os.ReadFile("../../testdata/migrations/v1_populated.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DROP SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	// pg_dump clears search_path for the session; keep the pool's own.
	sql := strings.ReplaceAll(string(raw), "SELECT pg_catalog.set_config('search_path', '', false);", "")
	if _, err := pool.Exec(ctx, strings.ReplaceAll(sql, "fixture_v1", schema)); err != nil {
		t.Fatal(err)
	}
	if v, err := postgres.SchemaVersion(ctx, pool); err != nil || v != 1 {
		t.Fatalf("fixture schema version %d (%v)", v, err)
	}
	strandM1Activation(t, pool)
	applied, err := postgres.Migrate(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if len(applied) != postgres.LatestVersion()-1 {
		t.Fatalf("applied %v", applied)
	}

	e := newEnvOn(t, pool)
	check := func() map[string]agent.Status {
		rows, err := pool.Query(ctx, `SELECT id FROM agents ORDER BY id`)
		if err != nil {
			t.Fatal(err)
		}
		var agentIDs []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			agentIDs = append(agentIDs, id)
		}
		if len(agentIDs) != 5 {
			t.Fatalf("%d agents in fixture", len(agentIDs))
		}
		out := map[string]agent.Status{}
		for _, id := range agentIDs {
			events, err := e.store.Journal(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			replayed, err := agent.Replay(events)
			if err != nil {
				t.Fatalf("%s: %v", id, err)
			}
			stored, err := e.store.Agent(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			rj, _ := json.Marshal(replayed)
			sj, _ := json.Marshal(stored)
			if string(rj) != string(sj) {
				t.Fatalf("%s: replay differs from projection after upgrade\nreplay %s\nstored %s", id, rj, sj)
			}
			out[id] = stored.Status
		}
		return out
	}
	before := check()
	var queued string
	for id, st := range before {
		if st == agent.StatusRunning { // stranded by strandM1Activation
			queued = id
		}
	}
	if queued == "" {
		t.Fatalf("fixture has no queued agent: %v", before)
	}
	var swarmID string
	if err := pool.QueryRow(ctx, `SELECT swarm_id FROM agents WHERE id = $1`, queued).Scan(&swarmID); err != nil {
		t.Fatal(err)
	}
	e.startWorker()
	if sw := e.waitTerminal(swarmID); sw.Status != "completed" {
		t.Fatalf("queued swarm ended %s", sw.Status)
	}
	after := check()
	statuses := []string{}
	for _, st := range after {
		statuses = append(statuses, string(st))
	}
	slices.Sort(statuses)
	if strings.Join(statuses, ",") != "completed,completed,failed,failed,failed" {
		t.Fatalf("statuses after upgrade run: %v", statuses)
	}
}

// strandM1Activation reproduces, on the schema-1 data, what an M1 process
// leaves behind when it dies right after committing agent.activated: the
// queued agent is running, its step item is leased to a dead owner with an
// expired lease, and its projection has no activation lease fields (M1 had
// none). Migration 0002 must backfill them so the step can be taken over.
func strandM1Activation(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	store := postgres.New(pool)
	var agentID, swarmID, itemID string
	var fence int64
	if err := pool.QueryRow(ctx, `UPDATE work_items SET state = 'leased', lease_owner = 'dead-m1-worker', fence = fence + 1,
		attempts = attempts + 1, lease_until = clock_timestamp() - interval '1 second'
		WHERE kind = 'agent.step' AND state = 'ready' RETURNING agent_id, swarm_id, id, fence`).Scan(&agentID, &swarmID, &itemID, &fence); err != nil {
		t.Fatalf("no queued step in the fixture: %v", err)
	}
	err := store.WithTx(ctx, func(ctx context.Context, tx ports.Tx) error {
		st, err := tx.LockAgent(ctx, agentID)
		if err != nil {
			return err
		}
		d, err := agent.Decide(st, agent.Activate{WorkItemID: itemID, Fence: fence}, agent.Env{Now: time.Now().UTC().Truncate(time.Microsecond), IDs: ids.Generator{}, CommandID: itemID})
		if err != nil {
			return err
		}
		next, err := agent.Evolve(st, d.Events)
		if err != nil {
			return err
		}
		if err := tx.UpdateAgent(ctx, next, st.Version); err != nil {
			return err
		}
		return tx.AppendAgentEvents(ctx, swarmID, []ports.JournalEntry{{Event: d.Events[0], StatusAfter: next.Status}})
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE agents SET state = state - 'activation_work_item' - 'activation_fence' WHERE id = $1`, agentID); err != nil {
		t.Fatal(err)
	}
}
