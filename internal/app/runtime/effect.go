package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/phucledien/ong/internal/app/ports"
	"github.com/phucledien/ong/internal/domain/agent"
	"github.com/phucledien/ong/internal/domain/effect"
)

// outcome is the result of one invocation, before it is committed.
type outcome struct {
	kind      effect.Outcome
	errorCode string
	result    json.RawMessage
	usage     json.RawMessage
	artifacts []ports.ProducedArtifact
	// retry schedules another attempt instead of recording a receipt.
	retry bool
}

var (
	// errAbandoned: interrupted by shutdown; nothing is recorded and the
	// effect stays dispatch_started for the next claimer.
	errAbandoned = errors.New("invocation abandoned during shutdown")
	// errLeaseLost: the heartbeat found the lease gone; another worker may
	// own the item now, so nothing is recorded.
	errLeaseLost = errors.New("lease lost during invocation")
)

type dispatch struct {
	eff     ports.EffectRecord
	agent   agent.State
	attempt ports.Attempt
}

// handleEffect dispatches one effect:
//  1. beginDispatch: decide what this claim means (first try, reclaim after a
//     crash, duplicate, cancelled agent) and commit the attempt marker;
//  2. invoke outside any transaction while a heartbeat renews the lease;
//  3. commit the receipt, accounting and wake-up atomically, or schedule a
//     retry with backoff.
func (w *Worker) handleEffect(ctx context.Context, l ports.Lease) error {
	w.fault("effect.before_marker:" + string(l.Kind))
	d, run, err := w.beginDispatch(ctx, l)
	if err != nil || !run {
		return err
	}
	out, err := w.invoke(ctx, l, d)
	if err != nil {
		return err
	}
	w.fault("effect.before_receipt:" + string(l.Kind))
	if out.retry {
		return w.scheduleRetry(ctx, l, d, out)
	}
	err = w.commitOutcome(ctx, l, d, out)
	if err == nil {
		w.fault("effect.after_receipt:" + string(l.Kind))
	}
	return err
}

// commitOutcome records the receipt and completes the work item, provided the
// lease is still held (a stale lease is rejected with ErrStaleLease).
func (w *Worker) commitOutcome(ctx context.Context, l ports.Lease, d dispatch, out outcome) error {
	return w.Store.WithTx(ctx, func(ctx context.Context, tx ports.Tx) error {
		sw, ag, eff, err := lockAll(ctx, tx, l)
		if err != nil {
			return err
		}
		if eff.Status != effect.StatusDispatchStarted {
			return fmt.Errorf("%w: effect %s is %s", ports.ErrVersionConflict, eff.ID, eff.Status)
		}
		if err := w.recordOutcome(ctx, tx, sw, ag, eff, d.attempt.ID, ports.AttemptFinished, out); err != nil {
			return err
		}
		return tx.CompleteWork(ctx, l)
	})
}

func lockAll(ctx context.Context, tx ports.Tx, l ports.Lease) (ports.SwarmRecord, agent.State, ports.EffectRecord, error) {
	sw, err := tx.LockSwarm(ctx, l.SwarmID)
	if err != nil {
		return sw, agent.State{}, ports.EffectRecord{}, err
	}
	ag, err := tx.LockAgent(ctx, l.AgentID)
	if err != nil {
		return sw, ag, ports.EffectRecord{}, err
	}
	eff, err := tx.LockEffect(ctx, l.EffectID)
	if err != nil {
		return sw, ag, eff, err
	}
	return sw, ag, eff, tx.CheckLease(ctx, l)
}

// beginDispatch is the single place that decides what a claim means.
func (w *Worker) beginDispatch(ctx context.Context, l ports.Lease) (dispatch, bool, error) {
	var d dispatch
	run := false
	err := w.Store.WithTx(ctx, func(ctx context.Context, tx ports.Tx) error {
		sw, ag, eff, err := lockAll(ctx, tx, l)
		if err != nil {
			return err
		}
		now := w.Clock.Now()
		done := func() error { return tx.CompleteWork(ctx, l) }
		uncertain := func(code string) error {
			last, err := tx.LastAttempt(ctx, eff.ID)
			if err != nil {
				return err
			}
			if err := w.recordOutcome(ctx, tx, sw, ag, eff, last.ID, ports.AttemptAbandoned, outcome{kind: effect.OutcomeUnknown, errorCode: code}); err != nil {
				return err
			}
			return done()
		}
		switch {
		case eff.Status.Terminal() || eff.Status == effect.StatusUnknown:
			return done() // duplicate delivery, or already waiting for an operator
		case ag.Status.Terminal() && eff.Status == effect.StatusPending:
			if err := tx.SetEffectStatus(ctx, eff.ID, effect.StatusPending, effect.StatusCancelledBeforeDispatch, now); err != nil {
				return err
			}
			return done()
		case ag.Status.Terminal():
			// An earlier attempt may have executed; keep that uncertainty on record.
			return uncertain("abandoned_after_terminal")
		case ag.Waiting == nil || ag.Waiting.EffectID != eff.ID:
			return fmt.Errorf("agent %s (%s) is not waiting for effect %s", ag.ID, ag.Status, eff.ID)
		}
		if eff.Status == effect.StatusDispatchStarted {
			// Reclaimed after the previous owner died or lost its lease. Its
			// attempt may have reached the provider (§7.3).
			if !effect.RetryAfterUncertainDispatch(eff.SafetyClass) {
				return uncertain("uncertain_dispatch")
			}
			if eff.Attempts >= w.Cfg.MaxEffectAttempts {
				return uncertain("max_attempts_exceeded")
			}
			last, err := tx.LastAttempt(ctx, eff.ID)
			if err != nil {
				return err
			}
			if err := tx.FinishAttempt(ctx, last.ID, ports.AttemptAbandoned, string(effect.OutcomeUnknown), "lease_expired", now); err != nil {
				return err
			}
		}
		d = dispatch{eff: eff, agent: ag, attempt: ports.Attempt{
			ID: w.IDs.NewID("at"), EffectID: eff.ID, AttemptNo: eff.Attempts + 1, WorkerID: w.Cfg.WorkerID, Fence: l.Fence}}
		if err := tx.InsertAttempt(ctx, d.attempt, now); err != nil {
			return err
		}
		if eff.Status == effect.StatusPending {
			if err := tx.SetEffectStatus(ctx, eff.ID, effect.StatusPending, effect.StatusDispatchStarted, now); err != nil {
				return err
			}
		}
		run = true
		return nil
	})
	return d, run, err
}

// recordOutcome writes the receipt, closes the attempt, moves the effect to
// its outcome and wakes the agent, all in the caller's transaction. A
// terminal agent keeps the receipt (and its usage) but is not woken.
func (w *Worker) recordOutcome(ctx context.Context, tx ports.Tx, sw ports.SwarmRecord, ag agent.State, eff ports.EffectRecord,
	attemptID string, attemptStatus ports.AttemptStatus, out outcome) error {
	now := w.Clock.Now()
	var artifactIDs []string
	var refs []map[string]any
	for _, a := range out.artifacts {
		id, err := tx.InsertArtifact(ctx, ports.ArtifactRecord{
			ID: w.IDs.NewID("ar"), SwarmID: sw.ID, SHA256: a.SHA256, Size: a.Size, MediaType: a.MediaType,
			StorageKey: a.StorageKey, ProducerEffectID: eff.ID, CreatedAt: now,
		})
		if err != nil {
			return err
		}
		artifactIDs = append(artifactIDs, id)
		refs = append(refs, map[string]any{"id": id, "sha256": a.SHA256, "size_bytes": a.Size, "media_type": a.MediaType})
	}
	result := out.result
	if eff.Kind == effect.KindTool && out.kind == effect.OutcomeSucceeded {
		result, _ = json.Marshal(map[string]any{"output": out.result, "artifacts": refs})
	}
	rc := ports.Receipt{ID: w.IDs.NewID("rc"), EffectID: eff.ID, AttemptID: attemptID, Source: ports.SourceDispatch,
		Outcome: out.kind, ErrorCode: out.errorCode, Result: result, Usage: out.usage, CreatedAt: now}
	if err := tx.InsertReceipt(ctx, rc); err != nil {
		return err
	}
	if err := tx.FinishAttempt(ctx, attemptID, attemptStatus, string(out.kind), out.errorCode, now); err != nil {
		return err
	}
	if err := tx.SetEffectStatus(ctx, eff.ID, eff.Status, out.kind.Status(), now); err != nil {
		return err
	}
	kind := agent.WaitModel
	if eff.Kind == effect.KindTool {
		kind = agent.WaitTool
	}
	d, err := agent.Decide(ag, agent.RecordReceipt{Kind: kind, EffectID: eff.ID, ReceiptID: rc.ID, Outcome: out.kind, ArtifactIDs: artifactIDs},
		agent.Env{Now: now, IDs: w.IDs, CommandID: rc.ID})
	switch {
	case errors.Is(err, agent.ErrTerminal):
		w.Log.Info("late receipt recorded for terminal agent", "agent_id", ag.ID, "effect_id", eff.ID, "outcome", out.kind)
		return nil
	case err != nil:
		return err
	}
	_, err = w.Journal.Commit(ctx, tx, sw, ag, d, now)
	return err
}

// scheduleRetry closes the attempt, returns the effect to pending and makes
// the work item available after a backoff. No receipt is written: only the
// final outcome of an effect gets one.
func (w *Worker) scheduleRetry(ctx context.Context, l ports.Lease, d dispatch, out outcome) error {
	delay := w.backoff(d.attempt.AttemptNo)
	return w.Store.WithTx(ctx, func(ctx context.Context, tx ports.Tx) error {
		eff, err := tx.LockEffect(ctx, d.eff.ID)
		if err != nil {
			return err
		}
		if err := tx.CheckLease(ctx, l); err != nil {
			return err
		}
		now := w.Clock.Now()
		if err := tx.FinishAttempt(ctx, d.attempt.ID, ports.AttemptFinished, ports.OutcomeRetryScheduled, out.errorCode, now); err != nil {
			return err
		}
		if err := tx.SetEffectStatus(ctx, eff.ID, effect.StatusDispatchStarted, effect.StatusPending, now); err != nil {
			return err
		}
		return tx.RescheduleWork(ctx, l, delay)
	})
}

// backoff is exponential with ±20% jitter, capped at RetryMaxDelay. The
// result is persisted in available_at, not slept on.
func (w *Worker) backoff(attemptNo int) time.Duration {
	d := w.Cfg.RetryBaseDelay << min(attemptNo-1, 20)
	if d > w.Cfg.RetryMaxDelay || d <= 0 {
		d = w.Cfg.RetryMaxDelay
	}
	return time.Duration(float64(d) * (0.8 + 0.4*rand.Float64()))
}

// invoke runs the call with a heartbeat that renews the lease. The heartbeat
// is stopped and joined before returning. If the lease is lost, the call is
// cancelled and nothing may be recorded.
func (w *Worker) invoke(ctx context.Context, l ports.Lease, d dispatch) (outcome, error) {
	hbCtx, stop := context.WithCancel(ctx)
	defer stop()
	var lost atomic.Bool
	var wg sync.WaitGroup
	wg.Go(func() {
		t := time.NewTicker(w.Cfg.HeartbeatInterval)
		defer t.Stop()
		for {
			select {
			case <-hbCtx.Done():
				return
			case <-t.C:
				err := w.Store.ExtendLease(hbCtx, l, w.Cfg.LeaseDuration)
				switch {
				case err == nil || hbCtx.Err() != nil:
				case errors.Is(err, ports.ErrStaleLease):
					lost.Store(true)
					stop()
					return
				default:
					w.Log.Warn("heartbeat failed; will retry", "work_item_id", l.WorkItemID, "error", err)
				}
			}
		}
	})
	var out outcome
	var err error
	switch d.eff.Kind {
	case effect.KindModel:
		out, err = w.invokeModel(hbCtx, ctx, d)
	case effect.KindTool:
		out, err = w.invokeTool(hbCtx, ctx, d)
	default:
		err = fmt.Errorf("unknown effect kind %q", d.eff.Kind)
	}
	stop()
	wg.Wait()
	if lost.Load() {
		return outcome{}, errLeaseLost
	}
	return out, err
}

// failure classifies an invocation error. Errors that mean "not executed"
// are definite and may be retried; anything else is unknown and is retried
// only for classes that tolerate repetition.
func (w *Worker) failure(err error, class effect.SafetyClass, attemptNo int) outcome {
	c := ports.ClassOf(err)
	more := attemptNo < w.Cfg.MaxEffectAttempts
	switch c {
	case ports.ErrInvalidRequest:
		return outcome{kind: effect.OutcomeDefinitelyFailed, errorCode: string(c)}
	case ports.ErrRateLimited, ports.ErrTransient:
		return outcome{kind: effect.OutcomeDefinitelyFailed, errorCode: string(c), retry: more}
	default:
		return outcome{kind: effect.OutcomeUnknown, errorCode: string(c), retry: more && effect.RetryAfterUncertainDispatch(class)}
	}
}

func shutdownInterrupted(ctx context.Context, err error) bool {
	return ctx.Err() != nil && (errors.Is(err, context.Canceled) || ports.ClassOf(err) == ports.ErrCancelled)
}

func (w *Worker) invokeModel(callCtx, ctx context.Context, d dispatch) (outcome, error) {
	var req effect.ModelRequest
	if err := json.Unmarshal(d.eff.Request, &req); err != nil {
		return outcome{}, fmt.Errorf("decode model request: %w", err)
	}
	history, err := w.context(ctx, d.agent)
	if err != nil {
		return outcome{}, err
	}
	callCtx, cancel := context.WithTimeout(callCtx, w.Cfg.EffectTimeout)
	defer cancel()
	ag := d.agent
	resp, err := w.Model.Generate(callCtx, ports.ModelRequest{
		OperationID: d.eff.OperationID, Attempt: d.attempt.AttemptNo, Model: ag.Model.Model, Fixture: ag.Model.Fixture,
		Turn: req.Turn, Goal: ag.Goal, Context: history, MaxOutputTokens: 4096,
	})
	if err != nil {
		if shutdownInterrupted(ctx, err) {
			return outcome{}, errAbandoned
		}
		return w.failure(err, d.eff.SafetyClass, d.attempt.AttemptNo), nil
	}
	usage, _ := json.Marshal(map[string]any{
		"provider": w.Model.ID(), "model": ag.Model.Model, "provider_request_id": resp.ProviderRequestID,
		"input_tokens": resp.Usage.InputTokens, "output_tokens": resp.Usage.OutputTokens,
	})
	if len(resp.Output) > agent.MaxModelOutputBytes || !json.Valid(resp.Output) {
		return outcome{kind: effect.OutcomeDefinitelyFailed, errorCode: "invalid_provider_response", usage: usage}, nil
	}
	return outcome{kind: effect.OutcomeSucceeded, result: resp.Output, usage: usage}, nil
}

// context assembles prior turns in commit order from the agent's history.
func (w *Worker) context(ctx context.Context, ag agent.State) ([]ports.ContextItem, error) {
	items := make([]ports.ContextItem, 0, len(ag.History))
	for _, h := range ag.History {
		r, err := w.Store.Receipt(ctx, h.ReceiptID)
		if err != nil {
			return nil, fmt.Errorf("context receipt %s: %w", h.ReceiptID, err)
		}
		it := ports.ContextItem{Kind: "model_output", EffectID: h.EffectID, Content: r.Result}
		if h.Kind == agent.WaitTool {
			it.Kind = "tool_result"
			var tr struct {
				Artifacts []struct {
					ID string `json:"id"`
				} `json:"artifacts"`
			}
			if len(r.Result) > 0 {
				if err := json.Unmarshal(r.Result, &tr); err != nil {
					return nil, err
				}
			}
			for _, a := range tr.Artifacts {
				it.ArtifactIDs = append(it.ArtifactIDs, a.ID)
			}
		}
		items = append(items, it)
	}
	return items, nil
}

func (w *Worker) invokeTool(callCtx, ctx context.Context, d dispatch) (outcome, error) {
	var req effect.ToolRequest
	if err := json.Unmarshal(d.eff.Request, &req); err != nil {
		return outcome{}, fmt.Errorf("decode tool request: %w", err)
	}
	// Dispatch-time policy check: registry and grants are checked again
	// here, never trusted from the decision that created the intent.
	tool, ok := w.Tools.Lookup(req.Tool)
	if !ok {
		return outcome{kind: effect.OutcomeDefinitelyFailed, errorCode: "unknown_tool"}, nil
	}
	if !d.agent.Grants.Allows(req.Tool) {
		return outcome{kind: effect.OutcomeDefinitelyFailed, errorCode: "policy_denied"}, nil
	}
	def := tool.Definition()
	if def.RequiresApproval {
		return outcome{kind: effect.OutcomeDefinitelyFailed, errorCode: "approval_required"}, nil // approvals arrive in M4
	}
	callCtx, cancel := context.WithTimeout(callCtx, min(def.Timeout, w.Cfg.EffectTimeout))
	defer cancel()
	res, err := tool.Execute(callCtx, ports.ToolRequest{SwarmID: d.eff.SwarmID, AgentID: d.eff.AgentID, OperationID: d.eff.OperationID, Arguments: req.Arguments})
	if err != nil {
		if shutdownInterrupted(ctx, err) {
			return outcome{}, errAbandoned
		}
		return w.failure(err, d.eff.SafetyClass, d.attempt.AttemptNo), nil
	}
	if len(res.Output) > w.Cfg.MaxToolOutputBytes || !json.Valid(res.Output) {
		return outcome{kind: effect.OutcomeDefinitelyFailed, errorCode: "invalid_tool_output"}, nil
	}
	return outcome{kind: effect.OutcomeSucceeded, result: res.Output, artifacts: slices.Clone(res.Artifacts)}, nil
}
