// Package scripted is a deterministic model provider driven by fixture
// scripts. A response depends only on (fixture, turn, goal, prior context),
// never on a process-local counter, so a restarted worker derives the same
// response for the same operation. It measures runtime mechanics, not model
// quality.
package scripted

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"sort"
	"time"

	"github.com/phucledien/ong/internal/app/ports"
)

//go:embed fixtures/*.json
var fixtureFS embed.FS

// ProviderID is the provider name used in model policies.
const ProviderID = "scripted"

// Turn is one scripted response.
type Turn struct {
	Output  json.RawMessage  `json:"output,omitempty"`
	Usage   ports.Usage      `json:"usage"`
	Error   ports.ErrorClass `json:"error,omitempty"`
	DelayMS int              `json:"delay_ms,omitempty"`
}

// Fixture is a named script.
type Fixture struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Turns       []Turn `json:"turns"`
}

// Provider implements ports.ModelProvider.
type Provider struct {
	fixtures map[string]Fixture
}

// New loads and validates every embedded fixture.
func New() (*Provider, error) {
	entries, err := fixtureFS.ReadDir("fixtures")
	if err != nil {
		return nil, err
	}
	p := &Provider{fixtures: map[string]Fixture{}}
	for _, e := range entries {
		raw, err := fixtureFS.ReadFile(path.Join("fixtures", e.Name()))
		if err != nil {
			return nil, err
		}
		var f Fixture
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&f); err != nil {
			return nil, fmt.Errorf("scripted: fixture %s: %w", e.Name(), err)
		}
		if f.Name+".json" != e.Name() || len(f.Turns) == 0 {
			return nil, fmt.Errorf("scripted: fixture %s: name must match file and have turns", e.Name())
		}
		for i, t := range f.Turns {
			if (len(t.Output) == 0) == (t.Error == "") {
				return nil, fmt.Errorf("scripted: fixture %s turn %d: exactly one of output or error", f.Name, i+1)
			}
		}
		p.fixtures[f.Name] = f
	}
	return p, nil
}

// ID returns the provider ID.
func (*Provider) ID() string { return ProviderID }

// Fixtures lists fixture names in order.
func (p *Provider) Fixtures() []string {
	out := make([]string, 0, len(p.fixtures))
	for n := range p.fixtures {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Has reports whether a fixture exists.
func (p *Provider) Has(name string) bool { _, ok := p.fixtures[name]; return ok }

// Generate returns the scripted response for req.Turn.
func (p *Provider) Generate(ctx context.Context, req ports.ModelRequest) (ports.ModelResponse, error) {
	f, ok := p.fixtures[req.Fixture]
	if !ok {
		return ports.ModelResponse{}, &ports.ProviderError{Class: ports.ErrInvalidRequest, Err: fmt.Errorf("unknown fixture %q", req.Fixture)}
	}
	if req.Turn < 1 || req.Turn > len(f.Turns) {
		return ports.ModelResponse{}, &ports.ProviderError{Class: ports.ErrInvalidRequest, Err: fmt.Errorf("fixture %q has no turn %d", f.Name, req.Turn)}
	}
	t := f.Turns[req.Turn-1]
	if t.DelayMS > 0 {
		select {
		case <-time.After(time.Duration(t.DelayMS) * time.Millisecond):
		case <-ctx.Done():
			return ports.ModelResponse{}, &ports.ProviderError{Class: ports.ErrCancelled, Err: ctx.Err()}
		}
	}
	if t.Error != "" {
		return ports.ModelResponse{}, &ports.ProviderError{Class: t.Error, Err: errors.New("scripted failure")}
	}
	out, err := substitute(t.Output, req)
	if err != nil {
		return ports.ModelResponse{}, &ports.ProviderError{Class: ports.ErrInvalidRequest, Err: err}
	}
	return ports.ModelResponse{
		Output:            out,
		FinishReason:      "stop",
		ProviderRequestID: "scripted:" + req.OperationID,
		Usage:             t.Usage,
	}, nil
}

// substitute replaces the exact string values "$goal" and "$last_artifact".
func substitute(raw json.RawMessage, req ports.ModelRequest) (json.RawMessage, error) {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	last := ""
	for _, c := range req.Context {
		if n := len(c.ArtifactIDs); n > 0 {
			last = c.ArtifactIDs[n-1]
		}
	}
	var walk func(any) (any, error)
	walk = func(x any) (any, error) {
		switch t := x.(type) {
		case string:
			switch t {
			case "$goal":
				return req.Goal, nil
			case "$last_artifact":
				if last == "" {
					return nil, errors.New("$last_artifact used before any tool produced an artifact")
				}
				return last, nil
			}
			return t, nil
		case map[string]any:
			for k, e := range t {
				var err error
				if t[k], err = walk(e); err != nil {
					return nil, err
				}
			}
			return t, nil
		case []any:
			for i, e := range t {
				var err error
				if t[i], err = walk(e); err != nil {
					return nil, err
				}
			}
			return t, nil
		}
		return x, nil
	}
	v, err := walk(v)
	if err != nil {
		return nil, err
	}
	return json.Marshal(v)
}
