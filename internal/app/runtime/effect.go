package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/phucledien/ong/internal/app/journal"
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
}

// errAbandoned means the invocation was interrupted (shutdown) and no receipt
// may be recorded: the effect stays dispatch_started for reconciliation.
var errAbandoned = errors.New("invocation abandoned during shutdown")

// handleEffect dispatches one effect: (1) commit the dispatch_started marker
// and attempt, (2) invoke outside any transaction, (3) commit the receipt,
// accounting and agent wake-up atomically.
func (w *Worker) handleEffect(ctx context.Context, l ports.Lease) error {
	var eff ports.EffectRecord
	var ag agent.State
	var attempt ports.Attempt
	skip := false
	err := w.Store.WithTx(ctx, func(ctx context.Context, tx ports.Tx) error {
		var err error
		if ag, err = tx.LockAgent(ctx, l.AgentID); err != nil {
			return err
		}
		if eff, err = tx.LockEffect(ctx, l.EffectID); err != nil {
			return err
		}
		if err := tx.CheckLease(ctx, l); err != nil {
			return err
		}
		now := w.Clock.Now()
		switch {
		case eff.Status.Terminal():
			skip = true // duplicate delivery of a finished effect
			return tx.CompleteWork(ctx, l)
		case eff.Status != effect.StatusPending:
			// A previous attempt may have reached the provider. Reconciling
			// that is M2 work; refuse to dispatch again blindly.
			return fmt.Errorf("effect %s is %s: reconciliation is not implemented (M2)", eff.ID, eff.Status)
		case ag.Status.Terminal():
			skip = true
			if err := tx.SetEffectStatus(ctx, eff.ID, effect.StatusPending, effect.StatusCancelledBeforeDispatch, now); err != nil {
				return err
			}
			return tx.CompleteWork(ctx, l)
		case ag.Waiting == nil || ag.Waiting.EffectID != eff.ID:
			return fmt.Errorf("agent %s (%s) is not waiting for effect %s", ag.ID, ag.Status, eff.ID)
		}
		attempt = ports.Attempt{ID: w.IDs.NewID("at"), EffectID: eff.ID, AttemptNo: eff.Attempts + 1, WorkerID: w.Cfg.WorkerID, Fence: l.Fence}
		if err := tx.InsertAttempt(ctx, attempt, now); err != nil {
			return err
		}
		return tx.SetEffectStatus(ctx, eff.ID, effect.StatusPending, effect.StatusDispatchStarted, now)
	})
	if err != nil || skip {
		return err
	}

	var out outcome
	switch eff.Kind {
	case effect.KindModel:
		out, err = w.invokeModel(ctx, eff, ag)
	case effect.KindTool:
		out, err = w.invokeTool(ctx, eff, ag)
	default:
		err = fmt.Errorf("unknown effect kind %q", eff.Kind)
	}
	if err != nil {
		return err
	}
	return w.commitReceipt(ctx, l, eff, attempt, out)
}

func (w *Worker) commitReceipt(ctx context.Context, l ports.Lease, eff ports.EffectRecord, attempt ports.Attempt, out outcome) error {
	return w.Store.WithTx(ctx, func(ctx context.Context, tx ports.Tx) error {
		sw, err := tx.LockSwarm(ctx, l.SwarmID)
		if err != nil {
			return err
		}
		ag, err := tx.LockAgent(ctx, l.AgentID)
		if err != nil {
			return err
		}
		cur, err := tx.LockEffect(ctx, eff.ID)
		if err != nil {
			return err
		}
		if err := tx.CheckLease(ctx, l); err != nil {
			return err
		}
		if cur.Status != effect.StatusDispatchStarted {
			return fmt.Errorf("%w: effect %s is %s", ports.ErrVersionConflict, eff.ID, cur.Status)
		}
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
		rc := ports.Receipt{ID: w.IDs.NewID("rc"), EffectID: eff.ID, AttemptID: attempt.ID, Outcome: out.kind,
			ErrorCode: out.errorCode, Result: result, Usage: out.usage, CreatedAt: now}
		if err := tx.InsertReceipt(ctx, rc); err != nil {
			return err
		}
		if err := tx.FinishAttempt(ctx, attempt.ID, now); err != nil {
			return err
		}
		if err := tx.SetEffectStatus(ctx, eff.ID, effect.StatusDispatchStarted, out.kind.Status(), now); err != nil {
			return err
		}
		kind := agent.WaitModel
		if eff.Kind == effect.KindTool {
			kind = agent.WaitTool
		}
		d, err := agent.Decide(ag, agent.RecordReceipt{Kind: kind, EffectID: eff.ID, ReceiptID: rc.ID, Outcome: out.kind, ArtifactIDs: artifactIDs},
			agent.Env{Now: now, IDs: w.IDs, CommandID: l.WorkItemID})
		switch {
		case errors.Is(err, agent.ErrTerminal):
			// Late receipt for a terminal agent: keep the receipt and
			// accounting, do not wake the agent.
		case err != nil:
			return err
		default:
			if _, err := journal.Commit(ctx, tx, w.IDs, sw, ag, d, now); err != nil {
				return err
			}
		}
		return tx.CompleteWork(ctx, l)
	})
}

// classify maps an invocation error to a receipt outcome. Provider errors
// that mean "not executed" are definite; anything else is unknown.
func classify(err error) (effect.Outcome, string) {
	switch c := ports.ClassOf(err); c {
	case ports.ErrInvalidRequest, ports.ErrRateLimited, ports.ErrTransient:
		return effect.OutcomeDefinitelyFailed, string(c)
	default:
		return effect.OutcomeUnknown, string(c)
	}
}

func (w *Worker) shutdownInterrupted(ctx context.Context, err error) bool {
	return ctx.Err() != nil && (errors.Is(err, context.Canceled) || ports.ClassOf(err) == ports.ErrCancelled)
}

func (w *Worker) invokeModel(ctx context.Context, eff ports.EffectRecord, ag agent.State) (outcome, error) {
	var req effect.ModelRequest
	if err := json.Unmarshal(eff.Request, &req); err != nil {
		return outcome{}, fmt.Errorf("decode model request: %w", err)
	}
	history, err := w.context(ctx, ag)
	if err != nil {
		return outcome{}, err
	}
	callCtx, cancel := context.WithTimeout(ctx, w.Cfg.EffectTimeout)
	defer cancel()
	resp, err := w.Model.Generate(callCtx, ports.ModelRequest{
		OperationID: eff.OperationID, Model: ag.Model.Model, Fixture: ag.Model.Fixture, Turn: req.Turn,
		Goal: ag.Goal, Context: history, MaxOutputTokens: 4096,
	})
	if err != nil {
		if w.shutdownInterrupted(ctx, err) {
			return outcome{}, errAbandoned
		}
		kind, code := classify(err)
		return outcome{kind: kind, errorCode: code}, nil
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

func (w *Worker) invokeTool(ctx context.Context, eff ports.EffectRecord, ag agent.State) (outcome, error) {
	var req effect.ToolRequest
	if err := json.Unmarshal(eff.Request, &req); err != nil {
		return outcome{}, fmt.Errorf("decode tool request: %w", err)
	}
	// Dispatch-time policy check: the grant and registry are rechecked here,
	// not trusted from the decision that created the intent.
	tool, ok := w.Tools.Lookup(req.Tool)
	if !ok {
		return outcome{kind: effect.OutcomeDefinitelyFailed, errorCode: "unknown_tool"}, nil
	}
	if !ag.Grants.Allows(req.Tool) {
		return outcome{kind: effect.OutcomeDefinitelyFailed, errorCode: "policy_denied"}, nil
	}
	def := tool.Definition()
	if def.RequiresApproval {
		return outcome{kind: effect.OutcomeDefinitelyFailed, errorCode: "approval_required"}, nil // approvals arrive in M4
	}
	timeout := min(def.Timeout, w.Cfg.EffectTimeout)
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res, err := tool.Execute(callCtx, ports.ToolRequest{SwarmID: eff.SwarmID, AgentID: eff.AgentID, OperationID: eff.OperationID, Arguments: req.Arguments})
	if err != nil {
		if w.shutdownInterrupted(ctx, err) {
			return outcome{}, errAbandoned
		}
		kind, code := classify(err)
		return outcome{kind: kind, errorCode: code}, nil
	}
	if len(res.Output) > w.Cfg.MaxToolOutputBytes || !json.Valid(res.Output) {
		return outcome{kind: effect.OutcomeDefinitelyFailed, errorCode: "invalid_tool_output"}, nil
	}
	return outcome{kind: effect.OutcomeSucceeded, result: res.Output, artifacts: slices.Clone(res.Artifacts)}, nil
}
