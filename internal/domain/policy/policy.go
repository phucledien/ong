// Package policy holds capability grants and swarm limits. It performs no I/O.
package policy

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
)

// ErrInvalid marks an invalid grant or limit.
var ErrInvalid = errors.New("invalid policy")

var toolName = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)*$`)

// Grants is the deny-by-default set of tools an agent may call.
type Grants []string

// NewGrants validates, de-duplicates and sorts tool names.
func NewGrants(names ...string) (Grants, error) {
	seen := map[string]bool{}
	out := Grants{}
	for _, n := range names {
		if !toolName.MatchString(n) {
			return nil, fmt.Errorf("%w: bad tool name %q", ErrInvalid, n)
		}
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out, nil
}

// Allows reports whether tool is granted. An empty set allows nothing.
func (g Grants) Allows(tool string) bool {
	for _, n := range g {
		if n == tool {
			return true
		}
	}
	return false
}

// SwarmLimits are the per-swarm admission limits (§11.1).
type SwarmLimits struct {
	MaxAgents        int   `json:"max_agents"`
	MaxDepth         int   `json:"max_depth"`
	MaxStepsPerAgent int   `json:"max_steps_per_agent"`
	MaxTotalSteps    int   `json:"max_total_steps"`
	MaxCostMicroUSD  int64 `json:"max_cost_microusd"`
}

// DefaultSwarmLimits returns the specification's proposed defaults.
func DefaultSwarmLimits() SwarmLimits {
	return SwarmLimits{MaxAgents: 16, MaxDepth: 3, MaxStepsPerAgent: 20, MaxTotalSteps: 200, MaxCostMicroUSD: 2_000_000}
}

// Ceiling bounds what a request may ask for.
var Ceiling = SwarmLimits{MaxAgents: 1000, MaxDepth: 10, MaxStepsPerAgent: 1000, MaxTotalSteps: 100_000, MaxCostMicroUSD: 1_000_000_000}

// Validate checks every limit is positive and under Ceiling.
func (l SwarmLimits) Validate() error {
	check := func(name string, v, max int64) error {
		if v < 1 || v > max {
			return fmt.Errorf("%w: %s must be between 1 and %d, got %d", ErrInvalid, name, max, v)
		}
		return nil
	}
	return errors.Join(
		check("max_agents", int64(l.MaxAgents), int64(Ceiling.MaxAgents)),
		check("max_depth", int64(l.MaxDepth), int64(Ceiling.MaxDepth)),
		check("max_steps_per_agent", int64(l.MaxStepsPerAgent), int64(Ceiling.MaxStepsPerAgent)),
		check("max_total_steps", int64(l.MaxTotalSteps), int64(Ceiling.MaxTotalSteps)),
		check("max_cost_microusd", l.MaxCostMicroUSD, Ceiling.MaxCostMicroUSD),
	)
}

// AgentStepLimit is the step bound for one agent in a single-agent swarm: the
// smaller of the per-agent and total limits.
func (l SwarmLimits) AgentStepLimit() int {
	return min(l.MaxStepsPerAgent, l.MaxTotalSteps)
}
