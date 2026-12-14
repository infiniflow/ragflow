package pregel

import (
	"context"
	"fmt"
	"testing"

	"ragflow/internal/harness/graph/channels"
	"ragflow/internal/harness/graph/checkpoint"
	"ragflow/internal/harness/graph/constants"
	"ragflow/internal/harness/graph/graph"
	"ragflow/internal/harness/graph/types"
)

func newReducerGraph(t *testing.T) types.StateGraph {
	t.Helper()
	sg := graph.NewStateGraph(map[string]any{"total": 0})
	sg.AddChannel("total", channels.NewBinaryOperatorAggregate(0, channels.IntAdd))
	sg.AddNode("noop", func(ctx context.Context, state any) (any, error) { return map[string]any{}, nil })
	if err := sg.AddEdge(constants.Start, "noop"); err != nil {
		t.Fatal(err)
	}
	if err := sg.AddEdge("noop", constants.End); err != nil {
		t.Fatal(err)
	}
	return sg
}

// Fresh run must seed a reducer channel exactly once; before the fix the input
// was applied twice (0 + 10 + 10 = 20).
func TestInputAppliedOnceToReducer(t *testing.T) {
	eng := NewEngine(newReducerGraph(t), WithRecursionLimit(10))
	res, err := eng.RunSync(t.Context(), map[string]any{"total": 10})
	if err != nil {
		t.Fatalf("RunSync: %v", err)
	}
	total, ok := res.(map[string]any)["total"].(int)
	if !ok {
		t.Fatalf("total is %T, want int", res.(map[string]any)["total"])
	}
	if total != 10 {
		t.Fatalf("input applied more than once: total=%d, want 10", total)
	}
}

// Resume must NOT re-apply input on top of a loaded checkpoint: the checkpoint
// value wins (10), not checkpoint+input (110) and not input (100). Values
// restored from a checkpoint round-trip through JSON, so compare textually.
func TestInputNotAppliedWhenCheckpointLoaded(t *testing.T) {
	cp := checkpoint.NewMemorySaver()
	cfg := types.NewRunnableConfig()
	cfg.Configurable[constants.ConfigKeyThreadID] = "t1"
	eng := NewEngine(newReducerGraph(t), WithCheckpointer(cp), WithConfig(cfg))

	if _, err := eng.RunSync(t.Context(), map[string]any{"total": 10}); err != nil {
		t.Fatalf("first run: %v", err)
	}
	res, err := eng.RunSync(t.Context(), map[string]any{"total": 100})
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	if got := fmt.Sprint(res.(map[string]any)["total"]); got != "10" {
		t.Fatalf("input applied on resume: total=%s, want 10 (checkpoint value)", got)
	}
}
