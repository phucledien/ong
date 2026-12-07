// Package tools holds the explicit, deny-by-default tool registry and the
// safe built-in tools. There is no shell, network or arbitrary filesystem
// tool.
package tools

import (
	"fmt"

	"github.com/phucledien/ong/internal/app/ports"
	"github.com/phucledien/ong/internal/domain/effect"
)

// Registry implements ports.ToolRegistry. It is built once by the
// composition root; there is no global registration.
type Registry struct {
	byName map[string]ports.Tool
}

// NewRegistry registers tools, rejecting duplicates and invalid definitions.
func NewRegistry(ts ...ports.Tool) (*Registry, error) {
	r := &Registry{byName: map[string]ports.Tool{}}
	for _, t := range ts {
		d := t.Definition()
		if d.Name == "" || d.Version == "" || !d.SideEffectClass.Valid() || d.Timeout <= 0 {
			return nil, fmt.Errorf("tools: invalid definition %+v", d)
		}
		if _, dup := r.byName[d.Name]; dup {
			return nil, fmt.Errorf("tools: duplicate tool %q", d.Name)
		}
		r.byName[d.Name] = t
	}
	return r, nil
}

// Lookup returns a registered tool. Unknown names are denied.
func (r *Registry) Lookup(name string) (ports.Tool, bool) {
	t, ok := r.byName[name]
	return t, ok
}

// SafetyClasses maps each tool to its side-effect class.
func (r *Registry) SafetyClasses() map[string]effect.SafetyClass {
	out := make(map[string]effect.SafetyClass, len(r.byName))
	for n, t := range r.byName {
		out[n] = t.Definition().SideEffectClass
	}
	return out
}
