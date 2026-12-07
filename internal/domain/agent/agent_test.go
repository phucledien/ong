package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/phucledien/ong/internal/domain/effect"
	"github.com/phucledien/ong/internal/domain/policy"
)

type seqIDs struct{ n int }

func (s *seqIDs) NewID(prefix string) string { s.n++; return fmt.Sprintf("%s_%04d", prefix, s.n) }

var t0 = time.Date(2026, 12, 7, 7, 0, 0, 0, time.UTC)

type harness struct {
	t     *testing.T
	ids   *seqIDs
	now   time.Time
	state State
	log   []Event
}

func newHarness(t *testing.T, grants ...string) *harness {
	t.Helper()
	h := &harness{t: t, ids: &seqIDs{}, now: t0}
	g, err := policy.NewGrants(grants...)
	if err != nil {
		t.Fatal(err)
	}
	h.must(Create{AgentID: "ag_1", SwarmID: "sw_1", Role: "worker", Goal: "shout hello",
		Model: ModelPolicy{Provider: "scripted", Model: "scripted", Fixture: "f"}, Grants: g, Limits: Limits{MaxSteps: 10}})
	return h
}

func (h *harness) env() Env {
	h.now = h.now.Add(time.Second)
	return Env{Now: h.now, IDs: h.ids, CommandID: "cmd"}
}

func (h *harness) decide(c Command) (Decision, error) { return Decide(h.state, c, h.env()) }

func (h *harness) must(c Command) Decision {
	h.t.Helper()
	d, err := h.decide(c)
	if err != nil {
		h.t.Fatalf("decide %T: %v", c, err)
	}
	next, err := Evolve(h.state, d.Events)
	if err != nil {
		h.t.Fatalf("evolve %T: %v", c, err)
	}
	h.state = next
	h.log = append(h.log, d.Events...)
	return d
}

var tools = map[string]effect.SafetyClass{"text.transform": effect.SafetyIdempotentWrite}

func (h *harness) activate() { h.must(Activate{WorkItemID: "wi", Fence: 1}) }

func (h *harness) step(output string) Decision {
	in := ""
	if h.state.Pending != nil {
		in = h.state.Pending.ReceiptID
	}
	return h.must(Step{InputReceiptID: in, ModelOutput: []byte(output), Tools: tools})
}

func (h *harness) receipt(kind WaitKind, outcome effect.Outcome, artifacts ...string) {
	h.must(RecordReceipt{Kind: kind, EffectID: h.state.Waiting.EffectID, ReceiptID: h.ids.NewID("rc"), Outcome: outcome, ArtifactIDs: artifacts})
}

func types(evs []Event) []EventType {
	out := make([]EventType, len(evs))
	for i, e := range evs {
		out[i] = e.Type
	}
	return out
}

const toolCall = `{"action":"tool_call","tool":"text.transform","arguments":{"op":"uppercase","text":"hi"}}`

// runHappyPath drives model -> tool -> model -> final.
func runHappyPath(t *testing.T) *harness {
	h := newHarness(t, "text.transform")
	h.activate()
	d := h.step("")
	if len(d.Effects) != 1 || d.Effects[0].Kind != effect.KindModel || d.Effects[0].OperationID != "ag_1:model:1" {
		t.Fatalf("first step effects = %+v", d.Effects)
	}
	h.receipt(WaitModel, effect.OutcomeSucceeded)
	h.activate()
	d = h.step(toolCall)
	if len(d.Effects) != 1 || d.Effects[0].Kind != effect.KindTool || d.Effects[0].SafetyClass != effect.SafetyIdempotentWrite {
		t.Fatalf("tool step effects = %+v", d.Effects)
	}
	h.receipt(WaitTool, effect.OutcomeSucceeded, "ar_1")
	h.activate()
	h.step("")
	h.receipt(WaitModel, effect.OutcomeSucceeded)
	h.activate()
	h.step(`{"action":"final","output":{"summary":"done","artifact_id":"ar_1"}}`)
	return h
}

func TestHappyPath(t *testing.T) {
	h := runHappyPath(t)
	want := []EventType{
		EventCreated, EventScheduled,
		EventActivated, EventModelRequested, EventModelCompleted,
		EventActivated, EventToolRequested, EventToolCompleted,
		EventActivated, EventModelRequested, EventModelCompleted,
		EventActivated, EventCompleted,
	}
	if got := types(h.log); !reflect.DeepEqual(got, want) {
		t.Fatalf("events\n got %v\nwant %v", got, want)
	}
	s := h.state
	if s.Status != StatusCompleted || *s.ResultRef != "ar_1" || *s.ResultSummary != "done" {
		t.Fatalf("final state %+v", s)
	}
	if s.Version != int64(len(h.log)) || s.Steps != 4 || s.ModelTurns != 2 || s.ToolCalls != 1 || len(s.History) != 3 {
		t.Fatalf("counters %+v", s)
	}
	for i, e := range h.log {
		if e.Seq != int64(i+1) || e.AgentID != "ag_1" {
			t.Fatalf("event %d: seq %d agent %q", i, e.Seq, e.AgentID)
		}
	}
}

func TestReplayMatchesProjection(t *testing.T) {
	h := runHappyPath(t)
	// Round-trip every payload through its stored JSON form, as the database does.
	stored := make([]Event, len(h.log))
	for i, e := range h.log {
		raw, err := EncodePayload(e.Payload)
		if err != nil {
			t.Fatal(err)
		}
		p, err := DecodePayload(e.Type, e.SchemaVersion, raw)
		if err != nil {
			t.Fatal(err)
		}
		e.Payload = p
		stored[i] = e
	}
	for i := 0; i < 2; i++ {
		got, err := Replay(stored)
		if err != nil {
			t.Fatal(err)
		}
		gj, _ := json.Marshal(got)
		wj, _ := json.Marshal(h.state)
		if string(gj) != string(wj) {
			t.Fatalf("replay differs\n got %s\nwant %s", gj, wj)
		}
	}
}

func TestDecideDoesNotMutateState(t *testing.T) {
	h := newHarness(t, "text.transform")
	h.activate()
	h.step("")
	h.receipt(WaitModel, effect.OutcomeSucceeded)
	h.activate()
	before, _ := json.Marshal(h.state)
	if _, err := h.decide(Step{InputReceiptID: h.state.Pending.ReceiptID, ModelOutput: []byte(toolCall), Tools: tools}); err != nil {
		t.Fatal(err)
	}
	after, _ := json.Marshal(h.state)
	if string(before) != string(after) {
		t.Fatal("Decide mutated its input")
	}
}

func TestStepFailures(t *testing.T) {
	cases := []struct {
		name   string
		grants []string
		output string
		code   string
	}{
		{"ungranted tool", nil, toolCall, FailPolicyDenied},
		{"unregistered tool", []string{"text.transform", "other.tool"}, `{"action":"tool_call","tool":"other.tool","arguments":{}}`, FailUnknownTool},
		{"malformed output", []string{"text.transform"}, `{"action":"dance"}`, FailInvalidModelOutput},
		{"unknown field", []string{"text.transform"}, `{"action":"fail","reason":"x","extra":1}`, FailInvalidModelOutput},
		{"artifact not produced", []string{"text.transform"}, `{"action":"final","output":{"summary":"s","artifact_id":"ar_x"}}`, FailOutputContractViolated},
		{"empty summary", []string{"text.transform"}, `{"action":"final","output":{"summary":"","artifact_id":"ar_x"}}`, FailOutputContractViolated},
		{"model gives up", []string{"text.transform"}, `{"action":"fail","reason":"cannot"}`, FailModelReported},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, tc.grants...)
			h.activate()
			h.step("")
			h.receipt(WaitModel, effect.OutcomeSucceeded)
			h.activate()
			d := h.step(tc.output)
			if len(d.Effects) != 0 {
				t.Fatalf("failure produced effects %+v", d.Effects)
			}
			if h.state.Status != StatusFailed || *h.state.FailureCode != tc.code {
				t.Fatalf("status %s code %v, want failed %s", h.state.Status, h.state.FailureCode, tc.code)
			}
		})
	}
}

func TestFailedEffectFailsAgent(t *testing.T) {
	h := newHarness(t, "text.transform")
	h.activate()
	h.step("")
	h.receipt(WaitModel, effect.OutcomeDefinitelyFailed)
	h.activate()
	h.step("")
	if h.state.Status != StatusFailed || *h.state.FailureCode != FailModelFailed {
		t.Fatalf("got %s %v", h.state.Status, h.state.FailureCode)
	}
}

func TestUnknownToolOutcomePauses(t *testing.T) {
	h := newHarness(t, "text.transform")
	h.activate()
	h.step("")
	h.receipt(WaitModel, effect.OutcomeSucceeded)
	h.activate()
	h.step(toolCall)
	h.receipt(WaitTool, effect.OutcomeUnknown)
	if h.state.Status != StatusPaused || h.state.Waiting != nil || h.state.Pending != nil {
		t.Fatalf("got %+v", h.state)
	}
	if _, err := h.decide(Activate{WorkItemID: "wi", Fence: 2}); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("paused agent activated: %v", err)
	}
}

func TestStepLimit(t *testing.T) {
	h := newHarness(t, "text.transform")
	h.state.Limits.MaxSteps = 1
	h.activate()
	h.step("")
	h.receipt(WaitModel, effect.OutcomeSucceeded)
	h.activate()
	h.step(toolCall)
	if h.state.Status != StatusFailed || *h.state.FailureCode != FailStepLimitExceeded {
		t.Fatalf("got %s %v", h.state.Status, h.state.FailureCode)
	}
}

func TestReceiptMustMatchAwaitedEffect(t *testing.T) {
	h := newHarness(t, "text.transform")
	h.activate()
	h.step("")
	for _, c := range []RecordReceipt{
		{Kind: WaitModel, EffectID: "ef_other", ReceiptID: "rc", Outcome: effect.OutcomeSucceeded},
		{Kind: WaitTool, EffectID: h.state.Waiting.EffectID, ReceiptID: "rc", Outcome: effect.OutcomeSucceeded},
	} {
		if _, err := h.decide(c); !errors.Is(err, ErrReceiptMismatch) {
			t.Fatalf("%+v: err = %v", c, err)
		}
	}
	// A duplicate of an already consumed receipt is also rejected.
	eff := h.state.Waiting.EffectID
	h.receipt(WaitModel, effect.OutcomeSucceeded)
	if _, err := h.decide(RecordReceipt{Kind: WaitModel, EffectID: eff, ReceiptID: "rc_dup", Outcome: effect.OutcomeSucceeded}); !errors.Is(err, ErrReceiptMismatch) {
		t.Fatalf("duplicate receipt: %v", err)
	}
}

func TestTerminalAgentRejectsEverything(t *testing.T) {
	h := runHappyPath(t)
	for _, c := range []Command{
		Activate{WorkItemID: "wi", Fence: 9},
		Step{},
		RecordReceipt{Kind: WaitModel, EffectID: "ef_0003", ReceiptID: "rc_late", Outcome: effect.OutcomeSucceeded},
	} {
		if _, err := h.decide(c); !errors.Is(err, ErrTerminal) {
			t.Fatalf("%T on terminal agent: %v", c, err)
		}
	}
}

func TestStepInputMustMatchPending(t *testing.T) {
	h := newHarness(t, "text.transform")
	h.activate()
	h.step("")
	h.receipt(WaitModel, effect.OutcomeSucceeded)
	h.activate()
	if _, err := h.decide(Step{InputReceiptID: "rc_wrong", ModelOutput: []byte(toolCall), Tools: tools}); !errors.Is(err, ErrReceiptMismatch) {
		t.Fatalf("err = %v", err)
	}
}

func TestApplyRejectsBadSequences(t *testing.T) {
	h := runHappyPath(t)
	ev := h.log
	if _, err := Replay(ev[1:]); !errors.Is(err, ErrSequence) {
		t.Fatalf("missing created: %v", err)
	}
	if _, err := Replay(append(append([]Event{}, ev[:3]...), ev[4:]...)); !errors.Is(err, ErrSequence) {
		t.Fatalf("gap: %v", err)
	}
	s, _ := Replay(ev[:2])
	other := ev[2]
	other.AgentID = "ag_other"
	if _, err := Apply(s, other); !errors.Is(err, ErrSequence) {
		t.Fatalf("foreign event: %v", err)
	}
}

func TestDecodeRejectsUnknownSchema(t *testing.T) {
	if _, err := DecodePayload(EventFailed, 2, []byte(`{"code":"x","message":""}`)); !errors.Is(err, ErrUnsupportedSchema) {
		t.Fatalf("version: %v", err)
	}
	if _, err := DecodePayload("agent.teleported", 1, []byte(`{}`)); !errors.Is(err, ErrUnsupportedSchema) {
		t.Fatalf("type: %v", err)
	}
	if _, err := DecodePayload(EventFailed, 1, []byte(`{"code":""}`)); !errors.Is(err, ErrValidation) {
		t.Fatalf("validation: %v", err)
	}
}

func TestTransitionTable(t *testing.T) {
	for _, from := range AllStatuses {
		for _, to := range AllStatuses {
			got := CanTransition(from, to)
			if from.Terminal() && got {
				t.Errorf("terminal %s -> %s allowed", from, to)
			}
			if !from.Terminal() && to == StatusCancelled && !got {
				t.Errorf("%s cannot be cancelled", from)
			}
		}
	}
	for _, bad := range [][2]Status{{StatusReady, StatusCompleted}, {StatusWaitingModel, StatusRunning}, {StatusCreated, StatusRunning}, {StatusPaused, StatusRunning}} {
		if CanTransition(bad[0], bad[1]) {
			t.Errorf("%s -> %s should be rejected", bad[0], bad[1])
		}
	}
}

func TestParseModelAction(t *testing.T) {
	ok := []string{
		toolCall,
		`{"action":"final","output":{"summary":"s","artifact_id":"a"}}`,
		`{"action":"fail","reason":"r"}`,
	}
	for _, s := range ok {
		if _, err := ParseModelAction([]byte(s)); err != nil {
			t.Errorf("%s: %v", s, err)
		}
	}
	bad := []string{
		``, `[]`, `{"action":"tool_call","tool":"x","arguments":[1]}`, `{"action":"tool_call","arguments":{}}`,
		`{"action":"final"}`, `{"action":"final","output":{"summary":"s","artifact_id":"a"},"reason":"r"}`,
		`{"action":"fail"}`, toolCall + `{}`,
	}
	for _, s := range bad {
		if _, err := ParseModelAction([]byte(s)); !errors.Is(err, ErrValidation) {
			t.Errorf("%q accepted: %v", s, err)
		}
	}
}

func BenchmarkReplay(b *testing.B) {
	t := &testing.T{}
	h := runHappyPath(t)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Replay(h.log); err != nil {
			b.Fatal(err)
		}
	}
}
