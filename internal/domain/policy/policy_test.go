package policy

import (
	"errors"
	"reflect"
	"testing"
)

func TestGrants(t *testing.T) {
	g, err := NewGrants("text.transform", "artifact.read", "text.transform")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g, Grants{"artifact.read", "text.transform"}) {
		t.Fatalf("got %v", g)
	}
	if !g.Allows("artifact.read") || g.Allows("artifact.write") || (Grants{}).Allows("x") {
		t.Fatal("Allows is not deny-by-default")
	}
	for _, bad := range []string{"", "Shell", "../x", "a..b", "a b"} {
		if _, err := NewGrants(bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestSwarmLimits(t *testing.T) {
	d := DefaultSwarmLimits()
	if err := d.Validate(); err != nil {
		t.Fatal(err)
	}
	d.MaxTotalSteps = 5
	if d.AgentStepLimit() != 5 {
		t.Fatalf("step limit %d", d.AgentStepLimit())
	}
	d.MaxAgents = 0
	d.MaxCostMicroUSD = Ceiling.MaxCostMicroUSD + 1
	err := d.Validate()
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v", err)
	}
}
