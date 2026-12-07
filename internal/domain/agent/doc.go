// Package agent holds the pure agent state machine: states, commands,
// events, Decide and Apply.
//
// The package performs no I/O. Time, identifiers and nondeterministic inputs
// (model output, tool receipts) arrive as explicit arguments, so replaying the
// same ordered events always produces the same state.
package agent
