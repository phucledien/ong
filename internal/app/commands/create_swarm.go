// Package commands holds transactional use cases invoked by the API.
package commands

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/phucledien/ong/internal/app/journal"
	"github.com/phucledien/ong/internal/app/ports"
	"github.com/phucledien/ong/internal/domain/agent"
	"github.com/phucledien/ong/internal/domain/policy"
	"github.com/phucledien/ong/internal/domain/swarm"
)

// ErrInvalidInput marks a request that fails validation.
var ErrInvalidInput = errors.New("invalid input")

// MaxGoalBytes bounds a swarm goal.
const MaxGoalBytes = 4000

// Template describes how a swarm template creates its root agent.
type Template struct {
	Name           string
	Role           string
	Provider       string
	Model          string
	DefaultFixture string
	Grants         []string
}

// FixtureCatalog reports whether a scripted fixture exists.
type FixtureCatalog interface{ Has(name string) bool }

// PolicyRequest holds optional limit overrides; nil means "use default".
type PolicyRequest struct {
	MaxAgents        *int   `json:"max_agents,omitempty"`
	MaxDepth         *int   `json:"max_depth,omitempty"`
	MaxStepsPerAgent *int   `json:"max_steps_per_agent,omitempty"`
	MaxTotalSteps    *int   `json:"max_total_steps,omitempty"`
	MaxCostMicroUSD  *int64 `json:"max_cost_microusd,omitempty"`
}

// Inputs are template inputs.
type Inputs struct {
	Fixture string `json:"fixture,omitempty"`
}

// CreateSwarmRequest is the body of POST /v1/swarms.
type CreateSwarmRequest struct {
	Goal     string        `json:"goal"`
	Template string        `json:"template"`
	Policy   PolicyRequest `json:"policy"`
	Inputs   Inputs        `json:"inputs"`
}

// CreateSwarm creates swarms.
type CreateSwarm struct {
	Store     ports.Store
	Clock     ports.Clock
	IDs       ports.IDGenerator
	Templates map[string]Template
	Fixtures  FixtureCatalog
	Defaults  policy.SwarmLimits
	// Journal commits the root agent's first decision. Nil uses a committer
	// without snapshots.
	Journal *journal.Committer
}

// Result is the outcome of a create.
type Result struct {
	Swarm ports.SwarmRecord
	// Replayed is true when the idempotency key matched an earlier request.
	Replayed bool
}

func (c *CreateSwarm) limits(p PolicyRequest) policy.SwarmLimits {
	l := c.Defaults
	set := func(dst *int, v *int) {
		if v != nil {
			*dst = *v
		}
	}
	set(&l.MaxAgents, p.MaxAgents)
	set(&l.MaxDepth, p.MaxDepth)
	set(&l.MaxStepsPerAgent, p.MaxStepsPerAgent)
	set(&l.MaxTotalSteps, p.MaxTotalSteps)
	if p.MaxCostMicroUSD != nil {
		l.MaxCostMicroUSD = *p.MaxCostMicroUSD
	}
	return l
}

// Digest is the canonical request hash used for idempotency.
func Digest(req CreateSwarmRequest) string {
	raw, _ := json.Marshal(req) // struct field order is fixed, so this is canonical
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// Execute validates req and, in one transaction, records the idempotency
// key, inserts the swarm and its root agent, appends their events and
// enqueues the first activation.
func (c *CreateSwarm) Execute(ctx context.Context, owner, idempotencyKey string, req CreateSwarmRequest) (Result, error) {
	req.Goal = strings.TrimSpace(req.Goal)
	if req.Goal == "" || len(req.Goal) > MaxGoalBytes || !utf8.ValidString(req.Goal) {
		return Result{}, fmt.Errorf("%w: goal must be 1 to %d bytes of UTF-8", ErrInvalidInput, MaxGoalBytes)
	}
	tpl, ok := c.Templates[req.Template]
	if !ok {
		return Result{}, fmt.Errorf("%w: unknown template %q", ErrInvalidInput, req.Template)
	}
	fixture := req.Inputs.Fixture
	if fixture == "" {
		fixture = tpl.DefaultFixture
	}
	if tpl.Provider == "scripted" && !c.Fixtures.Has(fixture) {
		return Result{}, fmt.Errorf("%w: unknown fixture %q", ErrInvalidInput, fixture)
	}
	limits := c.limits(req.Policy)
	if err := limits.Validate(); err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	grants, err := policy.NewGrants(tpl.Grants...)
	if err != nil {
		return Result{}, err
	}
	if len(idempotencyKey) > 200 {
		return Result{}, fmt.Errorf("%w: Idempotency-Key longer than 200 bytes", ErrInvalidInput)
	}
	digest := Digest(req)
	inputs, _ := json.Marshal(Inputs{Fixture: fixture})

	var res Result
	err = c.Store.WithTx(ctx, func(ctx context.Context, tx ports.Tx) error {
		now := c.Clock.Now()
		swarmID := c.IDs.NewID("sw")
		if idempotencyKey != "" {
			existing, created, err := tx.ClaimIdempotencyKey(ctx, owner, idempotencyKey, digest, swarmID)
			if err != nil {
				return err
			}
			if !created {
				sw, err := tx.LockSwarm(ctx, existing)
				res = Result{Swarm: sw, Replayed: true}
				return err
			}
		}
		agentID := agent.ID(c.IDs.NewID("ag"))
		sw := ports.SwarmRecord{
			ID: swarmID, OwnerID: owner, Goal: req.Goal, Template: tpl.Name, Status: swarm.StatusRunning, Version: 1,
			Policy: limits, Inputs: inputs, RootAgentID: string(agentID), CreatedAt: now, UpdatedAt: now,
		}
		if err := tx.InsertSwarm(ctx, sw); err != nil {
			return err
		}
		created, _ := json.Marshal(map[string]any{"goal": sw.Goal, "template": sw.Template, "root_agent_id": agentID})
		if err := tx.AppendSwarmEvent(ctx, ports.SwarmEvent{SwarmID: swarmID, Type: swarm.EventCreated, AggregateType: "swarm",
			AggregateID: swarmID, Payload: created, CreatedAt: now}); err != nil {
			return err
		}
		d, err := agent.Decide(agent.State{}, agent.Create{
			AgentID: agentID, SwarmID: swarmID, Role: tpl.Role, Goal: req.Goal,
			Model:  agent.ModelPolicy{Provider: tpl.Provider, Model: tpl.Model, Fixture: fixture},
			Grants: grants, Limits: agent.Limits{MaxSteps: limits.AgentStepLimit()},
		}, agent.Env{Now: now, IDs: c.IDs, CommandID: idempotencyKey})
		if err != nil {
			return err
		}
		if _, err := c.committer().Commit(ctx, tx, sw, agent.State{}, d, now); err != nil {
			return err
		}
		sw.EventCursor = 1 + int64(len(d.Events))
		res = Result{Swarm: sw}
		return nil
	})
	return res, err
}

func (c *CreateSwarm) committer() *journal.Committer {
	if c.Journal != nil {
		return c.Journal
	}
	return &journal.Committer{IDs: c.IDs}
}
