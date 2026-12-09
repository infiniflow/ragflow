package opengauss

import (
	"slices"
	"testing"
)

// TestBuildPredicateMustNotListNegatesEachExclusion pins the list form of
// must_not: each element becomes its own "IS NOT TRUE" predicate. Memory recall
// sends the forgotten-message exclusion and the graph-scaffolding exclusion side
// by side, and folding them into one map would let a forgotten message through.
func TestBuildPredicateMustNotListNegatesEachExclusion(t *testing.T) {
	memory := make(map[string]columnMeta)
	for _, column := range memoryColumns {
		memory[column.name] = columnMeta{name: column.name, dataType: column.typeSQL}
	}
	sqlText, args, err := buildPredicate(map[string]any{
		"must_not": []any{
			map[string]any{"exists": "forget_at"},
			map[string]any{"message_type": []string{"entity", "link"}},
		},
	}, "memory", memory)
	if err != nil {
		t.Fatal(err)
	}
	const want = `(length("forget_at") > 0) IS NOT TRUE AND ("message_type_kwd" IN ($1, $2)) IS NOT TRUE`
	if sqlText != want {
		t.Fatalf("must_not list predicate = %q, want %q", sqlText, want)
	}
	if !slices.Equal(args, []any{"entity", "link"}) {
		t.Fatalf("args = %#v, want the message types", args)
	}
}

// TestPrepareFilterGroupsAcceptsMustNotList covers the validation pass that runs
// before the predicate builder: the list form must survive it, and a malformed
// element must be refused rather than dropped.
func TestPrepareFilterGroupsAcceptsMustNotList(t *testing.T) {
	prepared, err := prepareFilterGroups(map[string]any{
		"must_not": []any{
			map[string]any{"exists": "forget_at"},
			map[string]any{"message_type": []string{"entity"}},
		},
	}, "memory")
	if err != nil {
		t.Fatalf("prepareFilterGroups: %v", err)
	}
	if groups, ok := prepared["must_not"].([]map[string]any); !ok || len(groups) != 2 {
		t.Fatalf("prepared must_not = %#v, want two groups", prepared["must_not"])
	}
	if _, err := prepareFilterGroups(map[string]any{
		"must_not": []any{"forget_at"},
	}, "memory"); err == nil {
		t.Fatal("a must_not list element that is not a filter object must be refused")
	}
}
