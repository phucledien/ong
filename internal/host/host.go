// Package host is the composition root: it builds adapters from config,
// wires them into the application and runs the HTTP server and worker with
// clean shutdown.
package host

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"sync"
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
	"github.com/phucledien/ong/internal/config"
	"github.com/phucledien/ong/internal/ids"
	"github.com/phucledien/ong/internal/transport/httpapi"
)

// Templates are the swarm templates this build supports.
func Templates() map[string]commands.Template {
	return map[string]commands.Template{
		"scripted-single": {
			Name: "scripted-single", Role: "worker", Provider: scripted.ProviderID, Model: "scripted-v1",
			DefaultFixture: "scripted-single", Grants: []string{"text.transform"},
		},
	}
}

// NewLogger builds the structured logger.
func NewLogger(cfg config.Config) *slog.Logger {
	var lvl slog.Level
	_ = lvl.UnmarshalText([]byte(cfg.Log.Level))
	opts := &slog.HandlerOptions{Level: lvl}
	if cfg.Log.Format == "json" {
		return slog.New(slog.NewJSONHandler(os.Stderr, opts))
	}
	return slog.New(slog.NewTextHandler(os.Stderr, opts))
}

// App is a wired runtime.
type App struct {
	Cfg    config.Config
	Log    *slog.Logger
	Pool   *pgxpool.Pool
	Store  *postgres.Store
	Worker *runtime.Worker
	API    *httpapi.Server
}

// Build wires the application. It fails if the schema is not migrated.
func Build(ctx context.Context, cfg config.Config, log *slog.Logger, migrate bool) (*App, error) {
	pool, err := postgres.Open(ctx, cfg.Database.URL, cfg.Database.MaxConns)
	if err != nil {
		return nil, err
	}
	app, err := build(ctx, cfg, log, pool, migrate)
	if err != nil {
		pool.Close()
		return nil, err
	}
	return app, nil
}

func build(ctx context.Context, cfg config.Config, log *slog.Logger, pool *pgxpool.Pool, migrate bool) (*App, error) {
	if migrate {
		applied, err := postgres.Migrate(ctx, pool)
		if err != nil {
			return nil, err
		}
		log.Info("migrations applied", "applied", applied)
	}
	store := postgres.New(pool)
	if err := store.Ready(ctx); err != nil {
		return nil, err
	}
	artifacts, err := artifactfs.New(cfg.Artifacts.Dir)
	if err != nil {
		return nil, fmt.Errorf("artifact store: %w", err)
	}
	provider, err := scripted.New()
	if err != nil {
		return nil, err
	}
	toolset := []ports.Tool{tools.TextTransform{Artifacts: artifacts}}
	templates := Templates()
	var faults runtime.Faults
	if ext != nil {
		log.Warn("fault-injection build: not for production use")
		toolset = append(toolset, ext.tools(artifacts)...)
		for n, t := range ext.templates {
			templates[n] = t
		}
		for _, f := range ext.fixtures {
			if err := provider.Add(f); err != nil {
				return nil, err
			}
		}
		if faults, err = ext.faults(); err != nil {
			return nil, err
		}
	}
	registry, err := tools.NewRegistry(toolset...)
	if err != nil {
		return nil, err
	}
	gen, clock := ids.Generator{}, ids.SystemClock{}
	hostname, _ := os.Hostname()
	r := cfg.Runtime
	committer := &journal.Committer{IDs: gen, SnapshotEvery: int64(r.SnapshotEvery)}
	worker := &runtime.Worker{
		Store: store, Clock: clock, IDs: gen, Model: provider, Tools: registry, Artifacts: artifacts, Journal: committer, Faults: faults,
		Log: log.With("component", "worker"),
		Cfg: runtime.Config{
			WorkerID:        fmt.Sprintf("%s/%d/%s", hostname, os.Getpid(), gen.NewID("wk")),
			StepConcurrency: r.AgentStepConcurrency, ModelConcurrency: r.ModelConcurrency, ToolConcurrency: r.ToolConcurrency,
			ClaimBatchSize: r.ClaimBatchSize, PollInterval: r.PollInterval.D(), LeaseDuration: r.LeaseDuration.D(),
			EffectTimeout: r.EffectTimeout.D(), MaxToolOutputBytes: r.MaxToolOutputBytes, ShutdownGrace: r.ShutdownGrace.D(),
			HeartbeatInterval: r.HeartbeatInterval.D(), ReaperInterval: r.ReaperInterval.D(), MaxEffectAttempts: r.MaxEffectAttempts,
			RetryBaseDelay: r.RetryBaseDelay.D(), RetryMaxDelay: r.RetryMaxDelay.D(),
		},
	}
	var auth *httpapi.Authenticator
	if cfg.APITokens != "" {
		if auth, err = httpapi.ParseTokens(cfg.APITokens); err != nil {
			return nil, err // never fall back to open mode
		}
	}
	api := &httpapi.Server{
		Queries: store, IDs: gen, Log: log.With("component", "http"), Owner: cfg.OwnerID, Auth: auth,
		Artifacts: artifacts, MaxArtifactBytes: 64 << 20,
		Control: &commands.Control{Store: store, Clock: clock, IDs: gen, Journal: committer},
		SSEPoll: cfg.SSE.PollInterval.D(), SSEHeartbeat: cfg.SSE.Heartbeat.D(),
		Create: &commands.CreateSwarm{Store: store, Clock: clock, IDs: gen, Templates: templates, Fixtures: provider, Defaults: cfg.Limits(), Journal: committer},
	}
	return &App{Cfg: cfg, Log: log, Pool: pool, Store: store, Worker: worker, API: api}, nil
}

// Run serves HTTP and, when enabled, runs the worker until ctx is cancelled.
// Shutdown order: stop accepting requests and claims, let in-flight work
// drain for the grace period, then close the database pool.
func (a *App) Run(parent context.Context, ln net.Listener) error {
	defer a.Pool.Close()
	// ctx ends on a signal or when the listener fails, so the worker always stops.
	ctx, cancelRun := context.WithCancel(parent)
	defer cancelRun()
	a.API.Done = ctx.Done()
	srv := &http.Server{Handler: a.API.Handler(), ReadHeaderTimeout: 10 * time.Second}
	srv.BaseContext = func(net.Listener) context.Context { return context.WithoutCancel(ctx) }
	var wg sync.WaitGroup
	if a.Cfg.Runtime.WorkerEnabled {
		wg.Go(func() {
			if err := a.Worker.Run(ctx); err != nil {
				a.Log.Error("worker stopped", "error", err)
			}
		})
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()
	a.Log.Info("ong-server listening", "addr", ln.Addr().String(), "worker", a.Cfg.Runtime.WorkerEnabled,
		"database", a.Cfg.RedactedDatabaseURL(), "artifacts", a.Cfg.Artifacts.Dir)

	var err error
	select {
	case <-ctx.Done():
	case err = <-serveErr:
		a.Log.Error("http server failed", "error", err)
	}
	cancelRun()
	a.Log.Info("shutting down", "grace", a.Cfg.Runtime.ShutdownGrace.D())
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), a.Cfg.Runtime.ShutdownGrace.D())
	defer cancel()
	if serr := srv.Shutdown(sctx); serr != nil {
		_ = srv.Close() // SSE streams do not end on their own
	}
	wg.Wait()
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	a.Log.Info("stopped")
	return err
}
