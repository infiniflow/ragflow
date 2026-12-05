package component

import (
	"context"
	"testing"

	"ragflow/internal/ingestion/component/schema"
)

// TestTokenizerComponent_MemoryTargetUsesMemoryResolver pins the memory
// pipeline contract: with no kb_id the Tokenizer resolves its embedder from the
// memory the run belongs to, and embedding is no longer skipped as if the run
// were a side-effect-free canvas debug.
func TestTokenizerComponent_MemoryTargetUsesMemoryResolver(t *testing.T) {
	stub := newStubEmbedder(4)
	var gotTarget string
	previous := DefaultMemoryEmbedderResolver
	DefaultMemoryEmbedderResolver = func(_ context.Context, _ string, targetID string) (Embedder, string, error) {
		gotTarget = targetID
		return stub, "embd-memory", nil
	}
	t.Cleanup(func() { DefaultMemoryEmbedderResolver = previous })

	comp, err := NewTokenizerComponent(map[string]any{
		"search_method": []any{"embedding"},
		"fields":        []any{"text"},
	})
	if err != nil {
		t.Fatalf("NewTokenizerComponent: %v", err)
	}

	out, err := comp.Invoke(t.Context(), nil, map[string]any{
		"tenant_id":     "t1",
		"memory_id":     "mem-1",
		"name":          "session.txt",
		"output_format": "chunks",
		"chunks":        []map[string]any{{"text": "hello memory"}},
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if gotTarget != "mem-1" {
		t.Fatalf("memory resolver target = %q, want mem-1", gotTarget)
	}

	chunks, ok := schema.ChunkCarrierToMaps(out["chunks"])
	if !ok || len(chunks) != 1 {
		t.Fatalf("chunks = %#v", out["chunks"])
	}
	if chunks[0]["q_4_vec"] == nil {
		t.Fatalf("memory chunk has no embedding: %#v", chunks[0])
	}
}

// TestTokenizerComponent_NoTargetSkipsEmbedding keeps the dry-run contract: no
// kb_id and no memory_id still means "debug run, no embedding".
func TestTokenizerComponent_NoTargetSkipsEmbedding(t *testing.T) {
	called := false
	previous := DefaultMemoryEmbedderResolver
	DefaultMemoryEmbedderResolver = func(_ context.Context, _, _ string) (Embedder, string, error) {
		called = true
		return newStubEmbedder(4), "embd-memory", nil
	}
	t.Cleanup(func() { DefaultMemoryEmbedderResolver = previous })

	comp, err := NewTokenizerComponent(map[string]any{
		"search_method": []any{"embedding"},
		"fields":        []any{"text"},
	})
	if err != nil {
		t.Fatalf("NewTokenizerComponent: %v", err)
	}

	if _, err := comp.Invoke(t.Context(), nil, map[string]any{
		"tenant_id":     "t1",
		"name":          "debug.txt",
		"output_format": "chunks",
		"chunks":        []map[string]any{{"text": "debug run"}},
	}); err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if called {
		t.Fatal("memory resolver must not run without kb_id or memory_id")
	}
}
