// Package runtime runs bounded agent activations and effect dispatch. Each
// pool claims durable work items from the store; no goroutine is resident per
// agent, and no transaction is held open across a model or tool call.
package runtime

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/phucledien/ong/internal/app/ports"
)

// Config bounds the worker.
type Config struct {
	WorkerID           string
	StepConcurrency    int
	ModelConcurrency   int
	ToolConcurrency    int
	ClaimBatchSize     int
	PollInterval       time.Duration
	LeaseDuration      time.Duration
	EffectTimeout      time.Duration
	MaxToolOutputBytes int
	ShutdownGrace      time.Duration
}

// Worker executes activations and effects.
type Worker struct {
	Store     ports.Store
	Clock     ports.Clock
	IDs       ports.IDGenerator
	Model     ports.ModelProvider
	Tools     ports.ToolRegistry
	Artifacts ports.ArtifactStore
	Log       *slog.Logger
	Cfg       Config
}

type pool struct {
	name  string
	kinds []ports.WorkKind
	size  int
	run   func(context.Context, ports.Lease) error
}

// Run claims and executes work until ctx is cancelled. It then stops
// claiming and waits for in-flight handlers, which keep running for up to
// ShutdownGrace before their own context is cancelled. Work interrupted that
// way stays durable (leased, dispatch_started) for recovery.
func (w *Worker) Run(ctx context.Context) error {
	if w.Cfg.WorkerID == "" || w.Cfg.PollInterval <= 0 || w.Cfg.LeaseDuration <= 0 {
		return errors.New("runtime: incomplete worker config")
	}
	handlerCtx, cancelHandlers := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelHandlers()
	stop := context.AfterFunc(ctx, func() { time.AfterFunc(w.Cfg.ShutdownGrace, cancelHandlers) })
	defer stop()

	pools := []pool{
		{"step", []ports.WorkKind{ports.WorkAgentStep}, w.Cfg.StepConcurrency, w.handleStep},
		{"model", []ports.WorkKind{ports.WorkModelInvoke}, w.Cfg.ModelConcurrency, w.handleEffect},
		{"tool", []ports.WorkKind{ports.WorkToolInvoke}, w.Cfg.ToolConcurrency, w.handleEffect},
	}
	var wg sync.WaitGroup
	for _, p := range pools {
		wg.Go(func() { w.loop(ctx, handlerCtx, p) })
	}
	wg.Wait()
	return nil
}

func (w *Worker) loop(ctx, handlerCtx context.Context, p pool) {
	slots := make(chan struct{}, p.size)
	var inflight sync.WaitGroup
	defer inflight.Wait()
	freed := make(chan struct{}, 1)
	for {
		if ctx.Err() != nil {
			return
		}
		free := p.size - len(slots)
		n := 0
		if free > 0 {
			leases, err := w.Store.ClaimWork(ctx, ports.ClaimRequest{
				Kinds: p.kinds, Owner: w.Cfg.WorkerID, Limit: min(free, w.Cfg.ClaimBatchSize), LeaseDuration: w.Cfg.LeaseDuration,
			})
			if err != nil && ctx.Err() == nil {
				w.Log.Error("claim failed", "pool", p.name, "error", err)
			}
			n = len(leases)
			for _, l := range leases {
				slots <- struct{}{}
				inflight.Go(func() {
					defer func() {
						<-slots
						select {
						case freed <- struct{}{}:
						default:
						}
					}()
					w.runHandler(handlerCtx, p, l)
				})
			}
		}
		if n > 0 && n == free {
			continue // more work may be waiting
		}
		select {
		case <-ctx.Done():
			return
		case <-freed:
		case <-time.After(w.Cfg.PollInterval):
		}
	}
}

func (w *Worker) runHandler(ctx context.Context, p pool, l ports.Lease) {
	log := w.Log.With("pool", p.name, "work_item_id", l.WorkItemID, "swarm_id", l.SwarmID, "agent_id", l.AgentID,
		"effect_id", l.EffectID, "fence", l.Fence, "worker_id", l.Owner)
	start := time.Now()
	defer func() {
		if r := recover(); r != nil {
			log.Error("handler panicked; work item stays leased for recovery", "panic", fmt.Sprint(r))
		}
	}()
	if err := p.run(ctx, l); err != nil {
		if errors.Is(err, ports.ErrStaleLease) {
			log.Warn("stale lease: commit rejected", "error", err)
			return
		}
		log.Error("handler failed; work item stays leased for recovery", "error", err, "duration", time.Since(start))
		return
	}
	log.Debug("handled", "duration", time.Since(start))
}
