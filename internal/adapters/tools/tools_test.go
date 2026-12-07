package tools

import (
	"context"
	"encoding/json"
	"io"
	"testing"

	"github.com/phucledien/ong/internal/adapters/artifactfs"
	"github.com/phucledien/ong/internal/app/ports"
	"github.com/phucledien/ong/internal/domain/effect"
)

func TestTextTransform(t *testing.T) {
	ctx := context.Background()
	store, err := artifactfs.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tool := TextTransform{Artifacts: store}
	cases := map[string]string{"uppercase": "HELLO BIG WORLD", "lowercase": "hello big world", "reverse_words": "World big Hello", "word_count": "3"}
	for op, want := range cases {
		args, _ := json.Marshal(map[string]string{"op": op, "text": "Hello big World"})
		res, err := tool.Execute(ctx, ports.ToolRequest{Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", op, err)
		}
		r, err := store.Open(ctx, res.Artifacts[0].StorageKey)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(r)
		r.Close()
		if string(got) != want {
			t.Errorf("%s: got %q want %q", op, got, want)
		}
	}
	for _, bad := range []string{`{"op":"shell","text":"x"}`, `{"op":"uppercase"}`, `{"op":"uppercase","text":"x","path":"/etc"}`, `[]`} {
		_, err := tool.Execute(ctx, ports.ToolRequest{Arguments: json.RawMessage(bad)})
		if ports.ClassOf(err) != ports.ErrInvalidRequest {
			t.Errorf("%s: err = %v", bad, err)
		}
	}
}

func TestRegistryDenyByDefault(t *testing.T) {
	r, err := NewRegistry(TextTransform{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Lookup("shell.exec"); ok {
		t.Fatal("unknown tool found")
	}
	if c := r.SafetyClasses(); len(c) != 1 || c["text.transform"] != effect.SafetyIdempotentWrite {
		t.Fatalf("classes %v", c)
	}
	if _, err := NewRegistry(TextTransform{}, TextTransform{}); err == nil {
		t.Fatal("duplicate accepted")
	}
}
