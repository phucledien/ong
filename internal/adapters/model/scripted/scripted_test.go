package scripted

import (
	"context"
	"testing"

	"github.com/phucledien/ong/internal/app/ports"
	"github.com/phucledien/ong/internal/domain/agent"
)

func TestScriptedSingleIsDeterministic(t *testing.T) {
	p, err := New()
	if err != nil {
		t.Fatal(err)
	}
	req := ports.ModelRequest{OperationID: "ag:model:1", Fixture: "scripted-single", Turn: 1, Goal: "hello"}
	a, err := p.Generate(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	// A fresh provider (a restarted process) gives the same answer.
	p2, _ := New()
	b, _ := p2.Generate(context.Background(), req)
	if string(a.Output) != string(b.Output) || a.Usage != b.Usage {
		t.Fatalf("not deterministic: %s vs %s", a.Output, b.Output)
	}
	act, err := agent.ParseModelAction(a.Output)
	if err != nil || act.Action != agent.ActionToolCall || string(act.Arguments) != `{"op":"uppercase","text":"hello"}` {
		t.Fatalf("turn 1 = %s (%v)", a.Output, err)
	}
	req.Turn = 2
	req.Context = []ports.ContextItem{{Kind: "tool_result", ArtifactIDs: []string{"ar_1"}}}
	c, err := p.Generate(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	act, err = agent.ParseModelAction(c.Output)
	if err != nil || act.Output.ArtifactID != "ar_1" {
		t.Fatalf("turn 2 = %s (%v)", c.Output, err)
	}
}

func TestScriptedErrors(t *testing.T) {
	p, _ := New()
	ctx := context.Background()
	for name, req := range map[string]ports.ModelRequest{
		"unknown fixture": {Fixture: "nope", Turn: 1},
		"exhausted":       {Fixture: "scripted-single", Turn: 3},
		"no artifact yet": {Fixture: "scripted-single", Turn: 2},
		"injected":        {Fixture: "provider-error", Turn: 1},
	} {
		if _, err := p.Generate(ctx, req); ports.ClassOf(err) != ports.ErrInvalidRequest {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	for _, f := range p.Fixtures() {
		if !p.Has(f) {
			t.Fatal(f)
		}
	}
}
