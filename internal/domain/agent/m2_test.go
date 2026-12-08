package agent

import (
	"errors"
	"testing"

	"github.com/phucledien/ong/internal/domain/effect"
)

func TestActivationTakeover(t *testing.T) {
	h := newHarness(t, "text.transform")
	h.must(Activate{WorkItemID: "wi_a", Fence: 1})
	if h.state.ActivationWorkItem != "wi_a" || h.state.ActivationFence != 1 {
		t.Fatalf("activation not recorded: %+v", h.state)
	}
	// Same item, same or lower fence: a duplicate, rejected.
	for _, c := range []Activate{{WorkItemID: "wi_a", Fence: 1}, {WorkItemID: "wi_b", Fence: 5}} {
		if _, err := h.decide(c); !errors.Is(err, ErrInvalidTransition) {
			t.Fatalf("%+v: %v", c, err)
		}
	}
	// The reclaimed item (higher fence) takes over the running activation.
	h.must(Activate{WorkItemID: "wi_a", Fence: 2})
	if h.state.Status != StatusRunning || h.state.ActivationFence != 2 || h.state.Steps != 2 {
		t.Fatalf("takeover: %+v", h.state)
	}
	h.step("")
	if h.state.ActivationWorkItem != "" || h.state.ActivationFence != 0 {
		t.Fatal("activation lease kept after leaving running")
	}
}

func TestCancelFromAnyLiveState(t *testing.T) {
	for name, drive := range map[string]func(h *harness){
		"ready":         func(h *harness) {},
		"running":       func(h *harness) { h.activate() },
		"waiting_model": func(h *harness) { h.activate(); h.step("") },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, "text.transform")
			drive(h)
			h.must(Cancel{Reason: "operator"})
			s := h.state
			if s.Status != StatusCancelled || s.Waiting != nil || s.Pending != nil || *s.FailureCode != "cancelled" {
				t.Fatalf("%+v", s)
			}
			if _, err := h.decide(Cancel{Reason: "again"}); !errors.Is(err, ErrTerminal) {
				t.Fatalf("second cancel: %v", err)
			}
		})
	}
	h := newHarness(t)
	if _, err := h.decide(Cancel{}); !errors.Is(err, ErrValidation) {
		t.Fatalf("empty reason: %v", err)
	}
}

func TestResumeAfterUnknownToolOutcome(t *testing.T) {
	h := newHarness(t, "text.transform")
	h.activate()
	h.step("")
	h.receipt(WaitModel, effect.OutcomeSucceeded)
	h.activate()
	h.step(toolCall)
	eff := h.state.Waiting.EffectID
	h.receipt(WaitTool, effect.OutcomeUnknown)
	if h.state.Status != StatusPaused || *h.state.UnresolvedEffect != eff {
		t.Fatalf("not paused on %s: %+v", eff, h.state)
	}
	for _, bad := range []Resume{
		{EffectID: "ef_other", ReceiptID: "rc_x", Outcome: effect.OutcomeSucceeded},
		{EffectID: eff, ReceiptID: "rc_x", Outcome: effect.OutcomeUnknown},
	} {
		if _, err := h.decide(bad); err == nil {
			t.Fatalf("%+v accepted", bad)
		}
	}
	h.must(Resume{EffectID: eff, ReceiptID: "rc_reconciled", Outcome: effect.OutcomeSucceeded})
	s := h.state
	if s.Status != StatusReady || s.UnresolvedEffect != nil || s.FailureCode != nil || s.Pending.ReceiptID != "rc_reconciled" {
		t.Fatalf("after resume: %+v", s)
	}
	// The agent continues: a reconciled success leads to the next model turn.
	h.activate()
	d := h.step("")
	if len(d.Effects) != 1 || d.Effects[0].Kind != effect.KindModel {
		t.Fatalf("after resume step: %+v", d.Effects)
	}
	if _, err := Replay(h.log); err != nil {
		t.Fatal(err)
	}
	if _, err := h.decide(Resume{EffectID: eff, ReceiptID: "rc", Outcome: effect.OutcomeSucceeded}); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("resume of a running agent: %v", err)
	}
}

func TestRetryClassification(t *testing.T) {
	for c, want := range map[effect.SafetyClass]bool{
		effect.SafetyReadOnly: true, effect.SafetyIdempotentWrite: true, effect.SafetyModel: true,
		effect.SafetyQueryableWrite: false, effect.SafetyNonIdempotentWrite: false,
	} {
		if effect.RetryAfterUncertainDispatch(c) != want {
			t.Errorf("%s: want %v", c, want)
		}
	}
}
