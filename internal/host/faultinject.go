//go:build faultinject

package host

// This file is compiled only with -tags faultinject. It lets process-kill
// tests stop the server at an exact protocol barrier and adds a
// non-idempotent tool that writes to a fake remote service owned by the test.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/phucledien/ong/internal/adapters/model/scripted"
	"github.com/phucledien/ong/internal/app/commands"
	"github.com/phucledien/ong/internal/app/ports"
	"github.com/phucledien/ong/internal/app/runtime"
	"github.com/phucledien/ong/internal/domain/effect"
)

func init() {
	ext = &extension{
		faults: func() (runtime.Faults, error) {
			point := os.Getenv("ONG_FAULT_KILL_AT")
			if point == "" {
				return nil, nil
			}
			return killAt(point), nil
		},
		tools: func(arts ports.ArtifactStore) []ports.Tool {
			return []ports.Tool{remoteAppend{url: os.Getenv("ONG_FAULT_REMOTE_URL"), arts: arts}}
		},
		templates: map[string]commands.Template{
			"fault-remote-append": {
				Name: "fault-remote-append", Role: "worker", Provider: scripted.ProviderID, Model: "scripted-v1",
				DefaultFixture: "fault-remote-append", Grants: []string{"test.remote_append", "text.transform"},
			},
		},
		fixtures: []scripted.Fixture{{
			Name:        "fault-remote-append",
			Description: "Appends the goal to the fault-injection remote, upper-cases the goal, then completes with that artifact.",
			Turns: []scripted.Turn{
				{Output: json.RawMessage(`{"action":"tool_call","tool":"test.remote_append","arguments":{"text":"$goal"}}`)},
				{Output: json.RawMessage(`{"action":"tool_call","tool":"text.transform","arguments":{"op":"uppercase","text":"$goal"}}`)},
				{Output: json.RawMessage(`{"action":"final","output":{"summary":"Appended to the remote and transformed the goal.","artifact_id":"$last_artifact"}}`)},
			},
		}},
	}
}

// killAt sends SIGKILL to this process when the named point is reached: no
// deferred functions, no flushing, no graceful shutdown.
type killAt string

func (k killAt) Hit(point string) {
	if point == string(k) {
		fmt.Fprintf(os.Stderr, "faultinject: SIGKILL at %s\n", point)
		_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
		select {} // never returns
	}
}

// remoteAppend is a non-idempotent write: every call appends a record at the
// remote. Repeating it after an uncertain dispatch would duplicate the write.
type remoteAppend struct {
	url  string
	arts ports.ArtifactStore
}

func (remoteAppend) Definition() ports.ToolDefinition {
	return ports.ToolDefinition{
		Name: "test.remote_append", Version: "1",
		InputSchema:     json.RawMessage(`{"type":"object","required":["text"],"properties":{"text":{"type":"string"}}}`),
		SideEffectClass: effect.SafetyNonIdempotentWrite, Timeout: 10 * time.Second,
	}
}

func (r remoteAppend) Execute(ctx context.Context, req ports.ToolRequest) (ports.ToolResult, error) {
	var args struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(req.Arguments, &args); err != nil {
		return ports.ToolResult{}, &ports.ProviderError{Class: ports.ErrInvalidRequest, Err: err}
	}
	if r.url == "" {
		return ports.ToolResult{}, &ports.ProviderError{Class: ports.ErrInvalidRequest, Err: fmt.Errorf("ONG_FAULT_REMOTE_URL is not set")}
	}
	body, _ := json.Marshal(map[string]string{"operation_id": req.OperationID, "text": args.Text})
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, r.url, bytes.NewReader(body))
	if err != nil {
		return ports.ToolResult{}, err
	}
	resp, err := http.DefaultClient.Do(hreq)
	if err != nil {
		return ports.ToolResult{}, err // unknown: the write may have happened
	}
	defer resp.Body.Close()
	ack, err := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if err != nil || resp.StatusCode != http.StatusOK {
		return ports.ToolResult{}, fmt.Errorf("remote: status %d: %v", resp.StatusCode, err)
	}
	blob, err := r.arts.Put(ctx, strings.NewReader(string(ack)), 1<<16)
	if err != nil {
		return ports.ToolResult{}, err
	}
	out, _ := json.Marshal(map[string]string{"ack": strings.TrimSpace(string(ack))})
	return ports.ToolResult{Output: out, Artifacts: []ports.ProducedArtifact{{Blob: blob, MediaType: "application/json"}}}, nil
}
