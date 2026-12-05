package types

import "errors"

var ErrChunkGroupingUnsupported = errors.New("chunk grouping is unsupported")

// ChunkGroupRequest groups a filter-only search within one dataset. Field values
// retain their stored shape, except when grouping a single list field by member.
type ChunkGroupRequest struct {
	IndexName string
	DatasetID string
	Filter    map[string]any
	Fields    []string

	// ScalarFields identifies grouping fields that always hold a single value.
	// Adapters can bucket those fields directly without preserving list shape.
	ScalarFields       []string
	RequireAnyField    []string
	IncludeUnavailable bool
	// RequireNonEmptyContent includes only rows with a non-empty string in content_with_weight.
	RequireNonEmptyContent bool
	// GroupByMember allows an adapter to group a single field by individual values.
	// For list fields, consumers of this mode use only the union of values.
	GroupByMember bool
}

type ChunkGroup struct {
	Fields map[string]any
	Count  int64
}

type ChunkGroupVisitor func(ChunkGroup) error

func AnyChunkFieldExists(fields []string) map[string]any {
	clauses := make([]map[string]any, 0, len(fields))
	for _, field := range fields {
		clauses = append(clauses, map[string]any{"exists": field})
	}
	return map[string]any{"or": clauses}
}
