package integration

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/phucledien/ong/internal/adapters/postgres"
	"github.com/phucledien/ong/internal/domain/agent"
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
		if st == agent.StatusReady {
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
