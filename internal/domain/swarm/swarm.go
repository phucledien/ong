// Package swarm holds swarm lifecycle rules. It performs no I/O.
package swarm

import "github.com/phucledien/ong/internal/domain/agent"

// Status is a swarm's lifecycle state.
type Status string

const (
	StatusRunning   Status = "running"
	StatusCompleted Status = "completed"
	StatusFailed    Status = "failed"
	StatusCancelled Status = "cancelled"
)

// Terminal reports whether s is final.
func (s Status) Terminal() bool {
	return s == StatusCompleted || s == StatusFailed || s == StatusCancelled
}

// Event types written to the swarm stream for swarm-level transitions.
const (
	EventCreated   = "swarm.created"
	EventCompleted = "swarm.completed"
	EventFailed    = "swarm.failed"
	EventCancelled = "swarm.cancelled"
)

// StatusAfterRootAgent returns the swarm status implied by its root agent in
// a single-agent swarm, and whether it changed from running.
func StatusAfterRootAgent(root agent.Status) (Status, bool) {
	switch root {
	case agent.StatusCompleted:
		return StatusCompleted, true
	case agent.StatusFailed:
		return StatusFailed, true
	case agent.StatusCancelled:
		return StatusCancelled, true
	}
	return StatusRunning, false
}
