package oceanbase

import (
	"slices"
	"testing"
)

// TestBuildFilterMustNotListNegatesEachExclusion pins the list form of must_not:
// each element becomes its own negated predicate. Memory recall sends the
// forgotten-message exclusion and the graph-scaffolding exclusion side by side,
// and folding them into one map would let a forgotten message through.
func TestBuildFilterMustNotListNegatesEachExclusion(t *testing.T) {
	where, args, err := buildFilter(map[string]interface{}{
		"must_not": []interface{}{
			map[string]interface{}{"exists": "forget_at"},
			map[string]interface{}{"message_type": []string{"entity", "link"}},
		},
	}, "memory", chunkTableSchema{})
	if err != nil {
		t.Fatal(err)
	}
	const want = "`forget_at` IS NULL AND NOT (`message_type_kwd` IN (?, ?))"
	if where != want {
		t.Fatalf("must_not list filter = %q, want %q", where, want)
	}
	if !slices.Equal(args, []interface{}{"entity", "link"}) {
		t.Fatalf("args = %#v, want the message types", args)
	}
}

// TestBuildFilterMustNotMapStaysOneExclusion keeps the map form negated as a
// whole, the reading the compiler's page_type_kwd alternative depends on.
func TestBuildFilterMustNotMapStaysOneExclusion(t *testing.T) {
	where, _, err := buildFilter(map[string]interface{}{
		"must_not": map[string]interface{}{
			"compile_kwd": "wiki",
			"exists":      "entity_type_kwd",
		},
	}, "chunk", chunkTableSchema{})
	if err != nil {
		t.Fatal(err)
	}
	const want = "NOT (`compile_kwd` = ? AND `entity_type_kwd` IS NOT NULL)"
	if where != want {
		t.Fatalf("must_not map filter = %q, want %q", where, want)
	}
}
