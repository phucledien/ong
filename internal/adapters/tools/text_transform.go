package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/phucledien/ong/internal/app/ports"
	"github.com/phucledien/ong/internal/domain/effect"
)

// MaxTextBytes bounds text.transform input.
const MaxTextBytes = 64 << 10

const textTransformSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["op", "text"],
  "properties": {
    "op": {"enum": ["uppercase", "lowercase", "reverse_words", "word_count"]},
    "text": {"type": "string", "maxLength": 65536}
  }
}`

// TextTransform is a deterministic tool: it transforms text and publishes the
// result as a content-addressed artifact. Re-running it with the same input
// produces the same artifact, so it is an idempotent write.
type TextTransform struct {
	Artifacts ports.ArtifactStore
}

type textArgs struct {
	Op   string  `json:"op"`
	Text *string `json:"text"`
}

// Definition describes the tool.
func (TextTransform) Definition() ports.ToolDefinition {
	return ports.ToolDefinition{
		Name:            "text.transform",
		Version:         "1",
		InputSchema:     json.RawMessage(textTransformSchema),
		SideEffectClass: effect.SafetyIdempotentWrite,
		Timeout:         5 * time.Second,
	}
}

func invalid(format string, a ...any) error {
	return &ports.ProviderError{Class: ports.ErrInvalidRequest, Err: fmt.Errorf(format, a...)}
}

// Execute validates arguments strictly, transforms, and stores the output.
func (t TextTransform) Execute(ctx context.Context, req ports.ToolRequest) (ports.ToolResult, error) {
	var a textArgs
	dec := json.NewDecoder(bytes.NewReader(req.Arguments))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&a); err != nil {
		return ports.ToolResult{}, invalid("text.transform arguments: %v", err)
	}
	if a.Text == nil {
		return ports.ToolResult{}, invalid("text is required")
	}
	text := *a.Text
	if len(text) > MaxTextBytes || !utf8.ValidString(text) {
		return ports.ToolResult{}, invalid("text must be valid UTF-8 up to %d bytes", MaxTextBytes)
	}
	var out string
	switch a.Op {
	case "uppercase":
		out = strings.ToUpper(text)
	case "lowercase":
		out = strings.ToLower(text)
	case "reverse_words":
		w := strings.Fields(text)
		slices.Reverse(w)
		out = strings.Join(w, " ")
	case "word_count":
		out = strconv.Itoa(len(strings.Fields(text)))
	default:
		return ports.ToolResult{}, invalid("unknown op %q", a.Op)
	}
	blob, err := t.Artifacts.Put(ctx, strings.NewReader(out), MaxTextBytes)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return ports.ToolResult{}, &ports.ProviderError{Class: ports.ErrCancelled, Err: err}
		}
		// Writes are content-addressed, so a failed put leaves no partial artifact.
		return ports.ToolResult{}, &ports.ProviderError{Class: ports.ErrTransient, Err: err}
	}
	output, _ := json.Marshal(map[string]any{"op": a.Op, "bytes": blob.Size, "sha256": blob.SHA256})
	return ports.ToolResult{
		Output:    output,
		Artifacts: []ports.ProducedArtifact{{Blob: blob, MediaType: "text/plain; charset=utf-8"}},
	}, nil
}
