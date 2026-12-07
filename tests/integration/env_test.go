// Package integration runs the runtime against a real PostgreSQL. Each test
// gets its own schema (internal/testutil/pgtest).
package integration

import (
	"context"
	"io/fs"
	"log/slog"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/phucledien/ong/internal/adapters/artifactfs"
	"github.com/phucledien/ong/internal/adapters/model/scripted"
	"github.com/phucledien/ong/internal/adapters/postgres"
	"github.com/phucledien/ong/internal/adapters/tools"
	"github.com/phucledien/ong/internal/app/commands"
	"github.com/phucledien/ong/internal/app/journal"
	"github.com/phucledien/ong/internal/app/ports"
	"github.com/phucledien/ong/internal/app/runtime"
	"github.com/phucledien/ong/internal/domain/policy"
	"github.com/phucledien/ong/internal/host"
	"github.com/phucledien/ong/internal/ids"
	"github.com/phucledien/ong/internal/testutil/pgtest"
)

type env struct {
	t         *testing.T
	pool      *pgxpool.Pool
	store     *postgres.Store
	artifacts *artifactfs.Store
	artDir    string
	create    *commands.CreateSwarm
	control   *commands.Control
	worker    *runtime.Worker
}

func newEnv(t *testing.T) *env {
	t.Helper()
	pool, _ := pgtest.Schema(t)
	return newEnvOn(t, pool)
}

// newEnvOn wires the runtime over an existing, migrated schema.
func newEnvOn(t *testing.T, pool *pgxpool.Pool) *env {
	t.Helper()
	dir := t.TempDir()
	arts, err := artifactfs.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	provider, err := scripted.New()
	if err != nil {
		t.Fatal(err)
	}
	reg, err := tools.NewRegistry(tools.TextTransform{Artifacts: arts})
	if err != nil {
		t.Fatal(err)
	}
	store := postgres.New(pool)
	gen, clock := ids.Generator{}, ids.SystemClock{}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	return &env{
		t: t, pool: pool, store: store, artifacts: arts, artDir: dir,
		create:  &commands.CreateSwarm{Store: store, Clock: clock, IDs: gen, Templates: host.Templates(), Fixtures: provider, Defaults: policy.DefaultSwarmLimits()},
		control: &commands.Control{Store: store, Clock: clock, IDs: gen, Journal: &journal.Committer{IDs: gen}},
		worker: &runtime.Worker{Store: store, Clock: clock, IDs: gen, Model: provider, Tools: reg, Artifacts: arts, Log: log,
			Cfg: runtime.Config{WorkerID: "test-worker", StepConcurrency: 4, ModelConcurrency: 2, ToolConcurrency: 2, ClaimBatchSize: 4,
				PollInterval: 10 * time.Millisecond, LeaseDuration: 30 * time.Second, EffectTimeout: 5 * time.Second,
				MaxToolOutputBytes: 262144, ShutdownGrace: 2 * time.Second, HeartbeatInterval: time.Second, ReaperInterval: 50 * time.Millisecond,
				MaxEffectAttempts: 3, RetryBaseDelay: 10 * time.Millisecond, RetryMaxDelay: 50 * time.Millisecond},
			Journal: &journal.Committer{IDs: gen, SnapshotEvery: 4}},
	}
}

// startWorker runs the worker until the test ends.
func (e *env) startWorker() {
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Go(func() {
		if err := e.worker.Run(ctx); err != nil {
			e.t.Error(err)
		}
	})
	e.t.Cleanup(func() { cancel(); wg.Wait() })
}

func (e *env) createSwarm(goal, fixture, key string) ports.SwarmRecord {
	e.t.Helper()
	res, err := e.create.Execute(context.Background(), "local", key, commands.CreateSwarmRequest{
		Goal: goal, Template: "scripted-single", Inputs: commands.Inputs{Fixture: fixture}})
	if err != nil {
		e.t.Fatal(err)
	}
	return res.Swarm
}

// waitTerminal polls until the swarm is completed or failed.
func (e *env) waitTerminal(id string) ports.SwarmRecord {
	e.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		sw, err := e.store.GetSwarm(context.Background(), "local", id)
		if err != nil {
			e.t.Fatal(err)
		}
		if sw.Status.Terminal() {
			return sw
		}
		time.Sleep(20 * time.Millisecond)
	}
	e.t.Fatalf("swarm %s did not finish", id)
	return ports.SwarmRecord{}
}

func (e *env) count(sql string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		e.t.Fatalf("%s: %v", sql, err)
	}
	return n
}

func (e *env) blobCount() int {
	n := 0
	fs.WalkDir(os.DirFS(e.artDir), "objects", func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			n++
		}
		return nil
	})
	return n
}
